package pkglogger_test

import (
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
)

var envs = map[string]string{
	"LOG_LEVEL": "trace",
}

func init() {
	envs := make(map[string]string)
	for _, env := range os.Environ() {
		if key, value, ok := strings.Cut(env, "="); ok && value != "" {
			envs[key] = value
		}
	}
}

func TestOpenTelemetry(t *testing.T) {
	ctx := t.Context()

	//initialize logger
	logger := pkglogger.NewOpenTelemetry()
	if err := logger.Configure(envs); err != nil {
		t.Log(err)
		return
	}
	if err := logger.Open(ctx); err != nil {
		t.Log(err)
		return
	}
	defer func() {
		_ = logger.Close(ctx)
	}()

	//execute logging
	id := uuid.New().String()
	t.Log(id)

	logger.Error(ctx, "Error Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	logger.Info(ctx, "Info Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	logger.Debug(ctx, "Debug Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	logger.Warn(ctx, "Warn Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	<-time.After(10 * time.Second)
}

func TestSlog(t *testing.T) {
	ctx := t.Context()

	logger := pkglogger.NewSlog()

	//initialize logger
	if err := logger.Configure(envs); err != nil {
		t.Log(err)
		return
	}
	if err := logger.Open(ctx); err != nil {
		t.Log(err)
		return
	}
	defer func() {
		_ = logger.Close(ctx)
	}()

	//execute logging
	id := uuid.New().String()
	t.Log(id)

	logger.Error(ctx, "Error Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	logger.Info(ctx, "Info Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	logger.Debug(ctx, "Debug Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	logger.Warn(ctx, "Warn Hello, World!",
		slog.String("component", "testLog"),
		slog.String("id", id),
	)

	//log error
	logger.Error(ctx, "unable to perform operation",
		pkgerrors.ErrorCommon{
			ErrorMessage: "not implemeneted",
			ErrorType:    pkgerrors.ErrorTypeNotImplemented,
			DataId:       &id,
		})
}
