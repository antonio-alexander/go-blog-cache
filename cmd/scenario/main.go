package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	client "github.com/antonio-alexander/go-blog-cache/internal/client"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"
	scenarios "github.com/antonio-alexander/go-blog-cache/internal/scenarios"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
)

var (
	Version   string
	GitCommit string
	GitBranch string
)

func init() {
	if Version = data.Version; Version == "" {
		Version = "<no_version_provided>"
	}
	if GitCommit = data.GitCommit; GitCommit == "" {
		GitCommit = "<no_git_commit>"
	}
	if GitBranch = data.GitBranch; GitBranch == "" {
		GitBranch = "<no_git_branch>"
	}
}

func main() {
	args := os.Args[1:]
	envs := make(map[string]string)
	for _, env := range os.Environ() {
		if s := strings.Split(env, "="); len(s) > 1 {
			envs[s[0]] = strings.Join(s[1:], "=")
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := Main(ctx, args, envs); err != nil {
		_, _ = os.Stderr.WriteString(err.Error())
		os.Exit(1)
	}
}

func createLogger(envs map[string]string) (interface {
	internal.Configurer
	internal.Opener
	pkglogger.Logger
}, error) {
	var logger interface {
		internal.Configurer
		internal.Opener
		pkglogger.Logger
	}

	switch envs["LOGGER_TYPE"] {
	case "structured":
		logger = pkglogger.NewSlog()
		if err := logger.Configure(envs); err != nil {
			return nil, err
		}
	case "open-telemetry":
		logger = pkglogger.NewOpenTelemetry()
		if err := logger.Configure(envs); err != nil {
			return nil, err
		}
	}
	return logger, nil
}

func Main(ctx context.Context, args []string, envs map[string]string) error {
	var clients []client.Client
	var wg sync.WaitGroup

	logger, err := createLogger(envs)
	if err != nil {
		return err
	}
	if err := logger.Open(ctx); err != nil {
		return err
	}
	defer func() {
		_ = logger.Close(ctx)
	}()

	//print version info
	logger.Info(ctx, "scenarios: go-blog-cache",
		slog.String("version", Version),
		slog.String("git_commit", GitCommit),
		slog.String("git_branch", GitBranch))

	//create clients
	nClients := 1
	if s, ok := envs["N_CLIENTS"]; ok {
		i, err := strconv.Atoi(s)
		if err == nil {
			nClients = i
		}
	}
	for range nClients {
		client := client.NewClient(logger)
		if err := client.Configure(envs); err != nil {
			return err
		}
		if err := client.Open(ctx); err != nil {
			return err
		}
		defer func() {
			if err := client.Close(context.Background()); err != nil {
				logger.Error(ctx, "error while closing client",
					slog.String("error", err.Error()))
			}
		}()
		clients = append(clients, client)
	}

	// execute scenario
	switch scenario := envs["SCENARIO"]; scenario {
	default:
		return pkgerrors.Must(pkgerrors.New("unsupported scenario"))
	case "stampeding_herd":
		logger.Info(ctx, "executing scenario", slog.String("scenario", scenario))
		if err := scenarios.ScenarioStampedingHerd(ctx, envs, logger, clients...); err != nil {
			logger.Error(ctx, "error while executing scenario",
				slog.String("scenario", scenario),
				slog.String("error", err.Error()))
		}
	case "sleep_saturation":
		logger.Info(ctx, "executing scenario", slog.String("scenario", scenario))
		if err := scenarios.ScenarioSleepSaturation(ctx, envs, logger, clients...); err != nil {
			logger.Error(ctx, "error while executing scenario",
				slog.String("scenario", scenario),
				slog.String("error", err.Error()))
		}
	}
	wg.Wait()
	return nil
}
