package logic

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	cache "github.com/antonio-alexander/go-blog-cache/internal/cache"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"
	sql "github.com/antonio-alexander/go-blog-cache/internal/sql"

	pkgcontext "github.com/antonio-alexander/go-blog-cache/internal/pkg/context"
	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
	pkgtracer "github.com/antonio-alexander/go-blog-cache/internal/pkg/tracer"

	"github.com/cenkalti/backoff/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type logic struct {
	pkglogger.Logger
	pkgtracer.Tracer
	pkgmetrics.Metrics
	cache  cache.Cache
	sql    sql.Sql
	config struct {
		cacheEnabled       bool
		cacheRetryInterval time.Duration
		cacheMaxRetries    uint
	}
	opened bool
}

func NewLogic(parameters ...any) interface {
	internal.Configurer
	internal.Opener
	Logic
} {
	l := &logic{
		Logger:  pkglogger.NewNull(),
		Metrics: pkgmetrics.NewNull(),
		Tracer:  pkgtracer.NewNull(),
	}
	for _, parameter := range parameters {
		switch v := parameter.(type) {
		case sql.Sql:
			l.sql = v
		case cache.Cache:
			l.cache = v
		case pkgmetrics.Metrics:
			l.Metrics = v
		case pkgtracer.Tracer:
			l.Tracer = v
		case pkglogger.Logger:
			l.Logger = v
		}
	}
	return l
}

func (l *logic) getBackoffOptions() []backoff.RetryOption {
	expOption := backoff.NewExponentialBackOff()
	expOption.InitialInterval = l.config.cacheRetryInterval
	return []backoff.RetryOption{
		backoff.WithMaxTries(uint(l.config.cacheMaxRetries)),
		backoff.WithBackOff(expOption),
	}
}

func (l *logic) Start(ctx context.Context, spanName string,
	opts ...trace.SpanStartOption) (context.Context, pkgtracer.Span) {
	opts = append(opts, trace.WithAttributes(attribute.String("package_name", "logic")))
	return l.Tracer.Start(ctx, spanName, opts...)
}

func (l *logic) Configure(envs map[string]string) error {
	//set defaults
	l.config.cacheRetryInterval = 100 * time.Millisecond
	l.config.cacheMaxRetries = 3

	if cacheEnabled, ok := envs["LOGIC_CACHE_ENABLED"]; ok {
		b, err := strconv.ParseBool(cacheEnabled)
		if err == nil {
			l.config.cacheEnabled = b
		}
	}
	if cacheRetryInterval, ok := envs["LOGIC_CACHE_RETRY_INTERVAL"]; ok {
		i, err := strconv.Atoi(cacheRetryInterval)
		if err == nil {
			l.config.cacheRetryInterval = time.Duration(i) * time.Millisecond
		}
	}
	if cacheMaxRetries, ok := envs["LOGIC_CACHE_MAX_RETRIES"]; ok {
		i, err := strconv.Atoi(cacheMaxRetries)
		if err == nil {
			l.config.cacheMaxRetries = uint(i)
		}
	}
	return nil
}

func (l *logic) Open(ctx context.Context) error {
	if l.opened {
		return nil
	}
	if l.config.cacheEnabled && l.cache == nil {
		return pkgerrors.Must(pkgerrors.New("cache enabled, but no cache set/configured"))
	}
	l.opened = true
	return nil
}

func (l *logic) Close(ctx context.Context) error {
	if !l.opened {
		return nil
	}
	l.opened = false
	return nil
}

func (l *logic) EmployeeCreate(ctx context.Context, employeePartial data.EmployeePartial) (*data.Employee, error) {
	if !l.opened {
		return nil, ErrLogicNotOpened
	}
	ctx, span := l.Start(ctx, "logic.employee_create")
	defer span.End()
	employee, err := l.sql.EmployeeCreate(ctx, employeePartial)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	if l.config.cacheEnabled {
		if err := l.cache.EmployeesSet(ctx, data.EmployeeSearch{}, employee); err != nil {
			span.RecordError(err)
		}
	}
	return employee, nil
}

func (l *logic) EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error) {
	if !l.opened {
		return nil, ErrLogicNotOpened
	}
	ctx, span := l.Start(ctx, "logic.employee_read")
	defer span.End()
	if l.config.cacheEnabled {
		retryAttempt := 0
		employee, err := backoff.Retry(ctx, func() (*data.Employee, error) {
			retryAttempt++
			ctx := pkgcontext.WithAttributes(ctx,
				slog.Int("cache_ retry_attempt", retryAttempt))
			employee, err := l.cache.EmployeeRead(ctx, empNo)
			if err != nil {
				switch {
				default:
					return nil, backoff.Permanent(err)
				case errors.Is(err, cache.ErrEmployeeNotCached),
					errors.Is(err, cache.ErrEmployeeReadAlreadySet):
					return nil, &backoff.RetryAfterError{}
				}
			}
			return employee, nil
		}, l.getBackoffOptions()...)
		if err == nil {
			return employee, nil
		}
		span.RecordError(err)
	}
	employee, err := l.sql.EmployeeRead(ctx, empNo)
	if err != nil {
		if errors.Is(err, pkgerrors.ErrNotFound) && l.config.cacheEnabled {
			if err := l.cache.EmployeesSetNotFound(ctx, empNo); err != nil {
				span.RecordError(err)
			}
		}
		span.RecordError(err)
		return nil, err
	}
	if l.config.cacheEnabled {
		if err := l.cache.EmployeesSet(ctx, data.EmployeeSearch{}, employee); err != nil {
			span.RecordError(err)
		}
	}
	return employee, nil
}

func (l *logic) EmployeesSearch(ctx context.Context, search data.EmployeeSearch) ([]*data.Employee, error) {
	if !l.opened {
		return nil, ErrLogicNotOpened
	}
	ctx, span := l.Start(ctx, "logic.employees_search")
	defer span.End()
	cacheable := false
	if l.config.cacheEnabled {
		retryAttempt := 0
		employees, err := backoff.Retry(ctx, func() ([]*data.Employee, error) {
			retryAttempt++
			ctx := pkgcontext.WithAttributes(ctx,
				slog.Int("cache_ retry_attempt", retryAttempt))
			employees, err := l.cache.EmployeesRead(ctx, search)
			if err != nil {
				switch {
				default:
					return nil, backoff.Permanent(err)
				case errors.Is(err, cache.ErrEmployeeNotCached),
					errors.Is(err, cache.ErrEmployeeReadAlreadySet):
					return nil, &backoff.RetryAfterError{}
				}
			}
			return employees, nil
		}, l.getBackoffOptions()...)
		if err == nil {
			return employees, nil
		}
		if errors.Is(err, pkgerrors.ErrNotCacheable) {
			cacheable = false
		}
		span.RecordError(err)
	}
	employees, err := l.sql.EmployeesSearch(ctx, search)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	if l.config.cacheEnabled && cacheable {
		if err := l.cache.EmployeesSet(ctx, search, employees...); err != nil {
			span.RecordError(err)
		}
	}
	return employees, nil
}

func (l *logic) EmployeeUpdate(ctx context.Context, empNo int64, employeePartial data.EmployeePartial) (*data.Employee, error) {
	if !l.opened {
		return nil, ErrLogicNotOpened
	}
	ctx, span := l.Start(ctx, "logic.employee_update")
	defer span.End()
	employee, err := l.sql.EmployeeUpdate(ctx, empNo, employeePartial)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	if l.config.cacheEnabled {
		if err := l.cache.EmployeesSet(ctx, data.EmployeeSearch{}, employee); err != nil {
			span.RecordError(err)
		}
	}
	return employee, nil
}

func (l *logic) EmployeeDelete(ctx context.Context, empNo int64) error {
	if !l.opened {
		return ErrLogicNotOpened
	}
	ctx, span := l.Start(ctx, "logic.employee_delete")
	defer span.End()
	if err := l.sql.EmployeeDelete(ctx, empNo); err != nil {
		span.RecordError(err)
		return err
	}
	if l.config.cacheEnabled {
		if err := l.cache.EmployeesDelete(ctx, empNo); err != nil {
			span.RecordError(err)
		}
	}
	return nil
}

func (l *logic) Sleep(ctx context.Context, s data.Sleep) (*data.Sleep, error) {
	if !l.opened {
		return nil, ErrLogicNotOpened
	}
	ctx, span := l.Start(ctx, "logic.sleep")
	defer span.End()
	if l.config.cacheEnabled {
		retryAttempt := 0
		sleep, err := backoff.Retry(ctx, func() (*data.Sleep, error) {
			retryAttempt++
			ctx := pkgcontext.WithAttributes(ctx,
				slog.Int("cache_ retry_attempt", retryAttempt))
			sleep, err := l.cache.SleepRead(ctx, s.Id)
			if err != nil {
				switch {
				default:
					return nil, backoff.Permanent(err)
				case errors.Is(err, cache.ErrEmployeeNotCached),
					errors.Is(err, cache.ErrEmployeeReadAlreadySet):
					return nil, &backoff.RetryAfterError{}
				}
			}
			return sleep, nil
		}, l.getBackoffOptions()...)
		if err == nil {
			time.Sleep(time.Duration(sleep.Duration) * time.Second)
			return sleep, nil
		}
		span.RecordError(err)
	}
	sleep, err := l.sql.Sleep(ctx, s)
	if err != nil {
		return nil, err
	}
	if l.config.cacheEnabled {
		if err := l.cache.SleepSet(ctx, &s); err != nil {
			span.RecordError(err)
		}
	}
	return sleep, nil
}
