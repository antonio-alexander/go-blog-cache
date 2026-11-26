package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	cache "github.com/antonio-alexander/go-blog-cache/internal/cache"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"
	logic "github.com/antonio-alexander/go-blog-cache/internal/logic"
	service "github.com/antonio-alexander/go-blog-cache/internal/service"
	sql "github.com/antonio-alexander/go-blog-cache/internal/sql"

	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
	pkgtracer "github.com/antonio-alexander/go-blog-cache/internal/pkg/tracer"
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
		if key, value, ok := strings.Cut(env, "="); ok && value != "" {
			envs[key] = value
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := Main(ctx, args, envs); err != nil {
		_, _ = os.Stderr.WriteString(err.Error())
		os.Exit(1)
	}
}

func setup(envs map[string]string) (interface {
	internal.Configurer
	internal.Opener
	pkglogger.Logger
}, []any, error) {
	var parameters []any
	var logger interface {
		internal.Configurer
		internal.Opener
		pkglogger.Logger
	}

	switch envs["LOGGER_TYPE"] {
	case "structured":
		logger = pkglogger.NewSlog()
		if err := logger.Configure(envs); err != nil {
			return nil, nil, err
		}
	case "open-telemetry":
		logger = pkglogger.NewOpenTelemetry()
		if err := logger.Configure(envs); err != nil {
			return nil, nil, err
		}
	}
	parameters = append(parameters, logger)
	switch envs["METRICS_TYPE"] {
	case "open-telemetry":
		metrics := pkgmetrics.NewOpenTelemetry(parameters...)
		if err := metrics.Configure(envs); err != nil {
			return nil, nil, err
		}
		parameters = append(parameters, metrics)
	}
	switch envs["TRACER_TYPE"] {
	case "open-telemetry":
		tracer := pkgtracer.NewOpenTelemetry(parameters...)
		if err := tracer.Configure(envs); err != nil {
			return nil, nil, err
		}
		parameters = append(parameters, tracer)
	}
	switch envs["CACHE_TYPE"] {
	default:
	case "memory":
		cache := cache.NewMemory(parameters...)
		if err := cache.Configure(envs); err != nil {
			return nil, nil, err
		}
		parameters = append(parameters, cache)
	case "redis":
		cache := cache.NewRedis(parameters...)
		if err := cache.Configure(envs); err != nil {
			return nil, nil, err
		}
		parameters = append(parameters, cache)
	}

	//sql
	sql := sql.NewMySql(parameters...)
	if err := sql.Configure(envs); err != nil {
		return nil, nil, err
	}
	parameters = append(parameters, sql)

	//logic
	logic := logic.NewLogic(parameters...)
	if err := logic.Configure(envs); err != nil {
		return nil, nil, err
	}
	parameters = append(parameters, logic)

	//service
	service := service.NewService(parameters...)
	if err := service.Configure(envs); err != nil {
		return nil, nil, err
	}
	parameters = append(parameters, service)
	return logger, parameters, nil
}

func Main(ctx context.Context, args []string, envs map[string]string) error {
	var wg sync.WaitGroup

	//create components and open
	logger, parameters, err := setup(envs)
	if err != nil {
		return err
	}
	if err := logger.Open(ctx); err != nil {
		return err
	}
	for _, parameter := range parameters {
		p, ok := parameter.(internal.Opener)
		if ok {
			if err := p.Open(ctx); err != nil {
				logger.Error(ctx, "error while opening component",
					slog.String("error", err.Error()))
				return err
			}
		}
	}
	defer func() {
		for _, parameter := range parameters {
			p, ok := parameter.(internal.Closer)
			if ok {
				if err := p.Close(ctx); err != nil {
					logger.Error(ctx, "error while closing component",
						slog.String("error", err.Error()))
				}
			}
		}
	}()

	//print version info
	logger.Info(ctx, "service: go-blog-cache",
		slog.String("version", Version),
		slog.String("git_commit", GitCommit),
		slog.String("git_branch", GitBranch))

	<-ctx.Done()
	wg.Wait()
	return nil
}
