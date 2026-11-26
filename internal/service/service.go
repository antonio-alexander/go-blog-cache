package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	cache "github.com/antonio-alexander/go-blog-cache/internal/cache"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"
	logic "github.com/antonio-alexander/go-blog-cache/internal/logic"

	pkgcontext "github.com/antonio-alexander/go-blog-cache/internal/pkg/context"
	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
	pkgtracer "github.com/antonio-alexander/go-blog-cache/internal/pkg/tracer"

	"github.com/rs/cors"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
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

type service struct {
	sync.WaitGroup
	pkglogger.Logger
	pkgtracer.Tracer
	pkgmetrics.Metrics
	logic.Logic
	cache  internal.Clearer
	config struct {
		address          string
		port             string
		timeout          time.Duration
		shutdownTimeout  time.Duration
		allowedOrigins   []string
		allowedMethods   []string
		allowedHeaders   []string
		allowCredentials bool
		corsDisabled     bool
		corsDebug        bool
	}
	ctx    context.Context
	cancel context.CancelFunc
	*pkgmetrics.Int64UpDownCounterHelper
	*pkgmetrics.Int64CounterHelper
	*pkgmetrics.Float64HistogramHelper
	*http.ServeMux
	*http.Server
	opened bool
}

func NewService(parameters ...any) interface {
	internal.Configurer
	internal.Opener
} {
	router := http.NewServeMux()
	s := &service{
		Logger:                   pkglogger.NewNull(),
		Metrics:                  pkgmetrics.NewNull(),
		Tracer:                   pkgtracer.NewNull(),
		Int64CounterHelper:       pkgmetrics.NewInt64CounterHelper(),
		Float64HistogramHelper:   pkgmetrics.NewFloat64HistogramHelper(),
		Int64UpDownCounterHelper: pkgmetrics.NewInt64UpDownCounterHelper(),
		ServeMux:                 router,
		Server: &http.Server{
			Handler: router,
		},
	}
	for _, parameter := range parameters {
		switch p := parameter.(type) {
		case interface {
			cache.Cache
			internal.Clearer
		}:
			s.cache = p
		case logic.Logic:
			s.Logic = p
		case pkgmetrics.Metrics:
			s.Metrics = p
		case pkgtracer.Tracer:
			s.Tracer = p
		case pkglogger.Logger:
			s.Logger = p
		}
	}
	return s
}

func (s *service) launchServer() error {
	started := make(chan struct{})
	chErr := make(chan error, 1)
	s.Go(func() {
		defer close(chErr)
		if !s.config.corsDisabled {
			s.Server.Handler = cors.New(cors.Options{
				AllowedOrigins:   s.config.allowedOrigins,
				AllowCredentials: s.config.allowCredentials,
				AllowedMethods:   s.config.allowedMethods,
				AllowedHeaders:   s.config.allowedHeaders,
				Debug:            s.config.corsDebug,
			}).Handler(s.ServeMux)
		}
		close(started)
		if err := s.ListenAndServe(); err != nil {
			chErr <- err
		}
	})
	<-started
	select {
	case err := <-chErr:
		// here we're accounting for a situation where the server closes unexexpectedly
		// but quickly (within a second of starting); this allows us to respond to errors such as
		// the port being already used
		return err
	case <-time.After(time.Second):
		s.Info(s.ctx, "started server",
			slog.String("address", s.Addr))
		return nil
	}
}

func (s *service) middlewareInitialize() middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := s.ExtractTrace(r)
			ctx = pkgcontext.WithAttributes(ctx,
				slog.String("correlation_id", getCorrelationId(r)),
				slog.String("request_id", internal.GenerateId()),
				slog.String("http.method", r.Method),
				slog.String("http.route", r.Pattern),
			)
			spanName := r.Method + " " + r.Pattern
			ctx, span := s.Start(ctx, spanName)
			defer span.End()
			r = r.WithContext(ctx)
			wWrapped := &responseWriterWrapper{ResponseWriter: w}
			next.ServeHTTP(wWrapped, r)
			switch wWrapped.statusCode {
			case http.StatusOK, http.StatusNoContent:
				span.SetStatus(codes.Ok, "")
			}
		})
	}
}

func (s *service) middlewareLatency() middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func(ctx context.Context, start time.Time) {
				duration := time.Since(start)
				s.Record(ctx, histogramNameDuration,
					duration.Seconds())
			}(r.Context(), time.Now())
			next.ServeHTTP(w, r)
		})
	}
}

func (s *service) middlewarePanic() middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func(ctx context.Context) {
				if recvr := recover(); recvr != nil {
					args := make([]slog.Attr, 0, 2)
					args = append(args, slog.String("stack_trace", string(debug.Stack())))
					args = append(args, slog.String("panic", fmt.Sprintf("%v", r)))
					if runErr, ok := recvr.(runtime.Error); ok {
						args = append(args, slog.String("runtime_error", runErr.Error()))
					}
					s.Warn(ctx, "panic has occurred", args)
				}
			}(r.Context())
			next.ServeHTTP(w, r)
		})
	}
}

func (s *service) middlewareRequest() middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			attrs := []attribute.KeyValue{
				attribute.String("http.method", r.Method),
				attribute.String("http.route", r.Pattern),
			}
			s.Int64UpDownCounterHelper.Add(ctx, counterNameInFlightRequests, 1,
				metric.WithAttributes(attrs...))
			defer s.Int64UpDownCounterHelper.Add(ctx, counterNameInFlightRequests, -1,
				metric.WithAttributes(attrs...))
			s.Int64CounterHelper.Add(ctx, counterNameRequestsTotal, 1,
				metric.WithAttributes(attrs...))
			wWrapped := &responseWriterWrapper{ResponseWriter: w}
			next.ServeHTTP(wWrapped, r)
			switch wWrapped.statusCode {
			default:
				s.Int64CounterHelper.Add(ctx, counterNameRequestsFailed, 1,
					metric.WithAttributes(append(attrs,
						attribute.Int("http.status_code", wWrapped.statusCode))...))
				if len(wWrapped.bytes) > 0 {
					e := &pkgerrors.ErrorCommon{
						ErrorMessage: "unexpected status code",
						ErrorType:    pkgerrors.ErrorTypeUnknown,
						DataId:       new(fmt.Sprint(wWrapped.statusCode)),
						Local:        true,
					}
					errCommon := &pkgerrors.ErrorCommon{}
					if err := json.Unmarshal(wWrapped.bytes, errCommon); err == nil &&
						errCommon.ErrorType != "" {
						e = errCommon
					}
					s.Error(ctx, "request failed", slog.Any("error", e))
				}
			case http.StatusOK, http.StatusNoContent:
				s.Int64CounterHelper.Add(ctx, counterNameRequestsSuccessful, 1,
					metric.WithAttributes(append(attrs,
						attribute.Int("http.status_code", wWrapped.statusCode))...))
			}
		})
	}
}

func (s *service) endpointDefault() func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, err := fmt.Fprintf(w,
			"go-blog-cache\n"+
				"Version: \"%s\"\n"+
				"Git Commit: \"%s\"\n"+
				"Git Branch: \"%s\"\n",
			Version, GitCommit, GitBranch); err != nil {
			s.Error(r.Context(), "error while writing bytes",
				slog.String("error", err.Error()))
		}
	}
}

func (s *service) endpointEmployeeCreate(w http.ResponseWriter, r *http.Request) {
	var employeeRequest data.Request

	ctx := pkgcontext.WithCorrelationId(r.Context(),
		getCorrelationId(r))
	bytes, err := io.ReadAll(r.Body)
	defer func() {
		_ = r.Body.Close()
	}()
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	if err := json.Unmarshal(bytes, &employeeRequest); err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	employee, err := s.EmployeeCreate(ctx, employeeRequest.EmployeePartial)
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	_ = handleResponse(w, nil, &data.Response{
		Employee: employee,
	})
}

func (s *service) endpointEmployeeRead(w http.ResponseWriter, r *http.Request) {
	ctx := pkgcontext.WithCorrelationId(r.Context(),
		getCorrelationId(r))
	empNo, err := empNoFromPath(r)
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	ctx = pkgcontext.WithAttributes(ctx,
		slog.Int64("employee_number", empNo))
	employee, err := s.EmployeeRead(ctx, empNo)
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	_ = handleResponse(w, nil, &data.Response{
		Employee: employee,
	})
}

func (s *service) endpointEmployeesSearch(w http.ResponseWriter, r *http.Request) {
	var search data.EmployeeSearch

	ctx := pkgcontext.WithCorrelationId(r.Context(),
		getCorrelationId(r))
	if err := r.ParseForm(); err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	search.FromParams(r.Form)
	employees, err := s.EmployeesSearch(ctx, search)
	if err != nil {
		_ = handleResponse(w, err)
		return
	}
	_ = handleResponse(w, nil, &data.Response{
		Employees: employees,
	})
}

func (s *service) endpointEmployeeUpdate(w http.ResponseWriter, r *http.Request) {
	var employeeRequest data.Request

	ctx := pkgcontext.WithCorrelationId(r.Context(),
		getCorrelationId(r))
	empNo, err := empNoFromPath(r)
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	bytes, err := io.ReadAll(r.Body)
	defer func() {
		_ = r.Body.Close()
	}()
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	if err := json.Unmarshal(bytes, &employeeRequest); err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	ctx = pkgcontext.WithAttributes(ctx,
		slog.Int64("employee_number", empNo))
	employee, err := s.EmployeeUpdate(ctx, empNo, employeeRequest.EmployeePartial)
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	_ = handleResponse(w, nil, &data.Response{
		Employee: employee,
	})
}

func (s *service) endpointEmployeeDelete(w http.ResponseWriter, r *http.Request) {
	ctx := pkgcontext.WithCorrelationId(r.Context(),
		getCorrelationId(r))
	empNo, err := empNoFromPath(r)
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	ctx = pkgcontext.WithAttributes(ctx,
		slog.Int64("employee_number", empNo))
	if err := s.EmployeeDelete(ctx, empNo); err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	_ = handleResponse(w, nil, nil)
}

func (s *service) endpointSleep(w http.ResponseWriter, r *http.Request) {
	var sleepRequest data.Sleep

	ctx := pkgcontext.WithCorrelationId(r.Context(),
		getCorrelationId(r))
	bytes, err := io.ReadAll(r.Body)
	defer func() {
		_ = r.Body.Close()
	}()
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	if err := json.Unmarshal(bytes, &sleepRequest); err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	if sleepRequest.Id != "" {
		ctx = pkgcontext.WithAttributes(ctx,
			slog.String("sleep_id", sleepRequest.Id))
	}
	sleep, err := s.Sleep(ctx, sleepRequest)
	if err != nil {
		_ = handleResponse(w, err, nil)
		return
	}
	_ = handleResponse(w, nil, sleep)
}

func (s *service) endpointCacheClear(w http.ResponseWriter, r *http.Request) {
	ctx := pkgcontext.WithCorrelationId(r.Context(),
		getCorrelationId(r))
	if s.cache != nil {
		if err := s.cache.Clear(ctx); err != nil {
			_ = handleResponse(w, err, nil)
			return
		}
	}
	_ = handleResponse(w, nil, nil)
}

func (s *service) handleFunc(path string, f http.HandlerFunc, middlewares ...middleware) {
	if len(middlewares) <= 0 {
		s.HandleFunc(path, f)
		return
	}
	s.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		final := http.Handler(f)
		for _, middleware := range slices.Backward(middlewares) {
			final = middleware(final)
		}
		final.ServeHTTP(w, r)
	})
}

func (s *service) buildRoutes() {
	middlewares := []middleware{
		s.middlewareInitialize(),
		s.middlewareLatency(),
		s.middlewarePanic(),
		s.middlewareRequest(),
	}

	s.handleFunc("/", s.endpointDefault(), middlewares...)
	s.handleFunc(data.RouteSleep, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodPost:
			s.endpointSleep(w, r)
		}
	}, middlewares...)
	s.handleFunc(data.RouteEmployeesSearch, s.endpointEmployeesSearch, middlewares...)
	s.handleFunc(data.RouteEmployees, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodPut:
			s.endpointEmployeeCreate(w, r)
		}
	}, middlewares...)
	s.handleFunc(data.RouteEmployeesEmpNo, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodGet:
			s.endpointEmployeeRead(w, r)
		case http.MethodPost:
			s.endpointEmployeeUpdate(w, r)
		case http.MethodDelete:
			s.endpointEmployeeDelete(w, r)
		}
	}, middlewares...)
	s.handleFunc(data.RouteCache, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodDelete:
			s.endpointCacheClear(w, r)
		}
	}, middlewares...)
}

func (s *service) Start(ctx context.Context, spanName string,
	opts ...trace.SpanStartOption) (context.Context, pkgtracer.Span) {
	opts = append(opts, trace.WithAttributes(attribute.String("package_name", "service")))
	return s.Tracer.Start(ctx, spanName, opts...)
}

func (s *service) Configure(envs map[string]string) error {
	if address, ok := envs["SERVICE_ADDRESS"]; ok {
		s.config.address = address
	}
	if port, ok := envs["SERVICE_PORT"]; ok {
		s.config.port = port
	}
	if shutdownTimeoutString, ok := envs["SERVICE_SHUTDOWN_TIMEOUT"]; ok {
		if shutdownTimeoutInt, err := strconv.Atoi(shutdownTimeoutString); err == nil {
			if timeout := time.Duration(shutdownTimeoutInt) * time.Second; timeout > 0 {
				s.config.shutdownTimeout = timeout
			}
		}
	}
	if allowCredentialsString, ok := envs["SERVICE_CORS_ALLOW_CREDENTIALS"]; ok {
		if allowCredentials, err := strconv.ParseBool(allowCredentialsString); err == nil {
			s.config.allowCredentials = allowCredentials
		}
	}
	if allowedOrigins, ok := envs["SERVICE_CORS_ALLOWED_ORIGINS"]; ok {
		s.config.allowedOrigins = strings.Split(allowedOrigins, ",")
	}
	if allowedMethods, ok := envs["SERVICE_CORS_ALLOWED_METHODS"]; ok {
		s.config.allowedMethods = strings.Split(allowedMethods, ",")
	}
	if allowedHeaders, ok := envs["SERVICE_CORS_ALLOWED_HEADERS"]; ok {
		s.config.allowedHeaders = strings.Split(allowedHeaders, ",")
	}
	if corsDisabledString, ok := envs["SERVICE_CORS_DISABLED"]; ok {
		if corsDisabled, err := strconv.ParseBool(corsDisabledString); err == nil {
			s.config.corsDisabled = corsDisabled
		}
	}
	if corsDebug, ok := envs["SERVICE_CORS_DEBUG"]; ok {
		if corsDebug, err := strconv.ParseBool(corsDebug); err == nil {
			s.config.corsDebug = corsDebug
		}
	}
	return nil
}

func (s *service) Open(ctx context.Context) error {
	if s.opened {
		return nil
	}
	meter := s.Meter(packageName)
	if err := createCounters(meter, s.Int64CounterHelper); err != nil {
		return err
	}
	if err := createUpDownCounters(meter, s.Int64UpDownCounterHelper); err != nil {
		return err
	}
	if err := createHistograms(meter, s.Float64HistogramHelper); err != nil {
		return err
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.Addr = strings.TrimSuffix(net.JoinHostPort(s.config.address, s.config.port), ":")
	s.buildRoutes()
	if err := s.launchServer(); err != nil {
		return err
	}
	return nil
}

func (s *service) Close(ctx context.Context) error {
	if !s.opened {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.config.shutdownTimeout)
	defer cancel()
	s.opened = false
	if err := s.Shutdown(ctx); err != nil {
		s.Error(ctx, "error while shutting down the server: %s", err)
	}
	s.cancel()
	s.Wait()
	return nil
}
