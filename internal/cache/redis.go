package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
	pkgtracer "github.com/antonio-alexander/go-blog-cache/internal/pkg/tracer"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type redisCache struct {
	sync.WaitGroup
	pkglogger.Logger
	pkgtracer.Tracer
	pkgmetrics.Metrics
	*pkgmetrics.Int64CounterHelper
	config struct {
		address                  string
		port                     string
		password                 string
		database                 int
		timeout                  time.Duration
		hashKeyEmployees         string
		hashKeyEmployeesReadSet  string
		hashKeyEmployeesNotFound string
		hashKeySleeps            string
		hashKeySleepsReadSet     string
		timeToLive               time.Duration
		readSetDisabled          bool
		readSetTimeToLive        time.Duration
		notFoundEnabled          bool
		notFoundTimeToLive       time.Duration
		idleReadExpireEnabled    bool
		bloomFilterEnabled       bool
		bloomFilterCapacity      int64
		bloomFilterErrorRate     float64
		bloomFilterKey           string
	}
	*redis.Client
	cacheSource string
	opened      bool
}

func NewRedis(parameters ...any) interface {
	internal.Configurer
	internal.Opener
	internal.Clearer
	Cache
} {
	c := &redisCache{
		Logger:             pkglogger.NewNull(),
		Metrics:            pkgmetrics.NewNull(),
		Tracer:             pkgtracer.NewNull(),
		Int64CounterHelper: pkgmetrics.NewInt64CounterHelper(),
		cacheSource:        "redis",
	}
	for _, parameter := range parameters {
		switch p := parameter.(type) {
		case pkgmetrics.Metrics:
			c.Metrics = p
		case pkgtracer.Tracer:
			c.Tracer = p
		case pkglogger.Logger:
			c.Logger = p
		}
	}
	return c
}

func (c *redisCache) setEmployeeReadSet(ctx context.Context, fields ...string) error {
	cmds := make([]*redis.BoolCmd, 0, len(fields))
	pipe := c.TxPipeline()
	for _, field := range fields {
		cmd := pipe.HSetNX(ctx, c.config.hashKeyEmployeesReadSet, field, "")
		_ = pipe.HExpire(ctx, c.config.hashKeyEmployeesReadSet, c.config.readSetTimeToLive, field)
		cmds = append(cmds, cmd)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		return err
	}
	readSet := false
	for _, cmd := range cmds {
		b, err := cmd.Result()
		if err != nil {
			return err
		}
		if !b {
			continue
		}
		readSet = true
		break
	}
	if readSet {
		return ErrEmployeeReadSet
	}
	return ErrEmployeeReadAlreadySet
}

func (c *redisCache) setSleepReadSet(ctx context.Context, fields ...string) error {
	cmds := make([]*redis.BoolCmd, 0, len(fields))
	pipe := c.TxPipeline()
	for _, field := range fields {
		cmd := pipe.HSetNX(ctx, c.config.hashKeySleepsReadSet, field, "")
		_ = pipe.HExpire(ctx, c.config.hashKeySleepsReadSet, c.config.readSetTimeToLive, field)
		cmds = append(cmds, cmd)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		return err
	}
	readSet := false
	for _, cmd := range cmds {
		b, err := cmd.Result()
		if err != nil {
			return err
		}
		if !b {
			continue
		}
		readSet = true
		break
	}
	if readSet {
		return ErrSleepReadSet
	}
	return ErrSleepReadAlreadySet
}

func (r *redisCache) Start(ctx context.Context, spanName string,
	opts ...trace.SpanStartOption) (context.Context, pkgtracer.Span) {
	opts = append(opts, trace.WithAttributes(
		attribute.String("cache_type", "redis"),
		attribute.String("package_name", "cache")))
	return r.Tracer.Start(ctx, spanName, opts...)
}

func (c *redisCache) Configure(envs map[string]string) error {
	//set defaults
	c.config.timeout = time.Second
	c.config.hashKeyEmployees = "employees"
	c.config.hashKeyEmployeesReadSet = "employees_read_set"
	c.config.hashKeyEmployeesNotFound = "employees_not_found"
	c.config.hashKeySleeps = "sleeps"
	c.config.hashKeySleepsReadSet = "sleeps_read_set"
	c.config.timeToLive = 2 * time.Second
	c.config.readSetTimeToLive = time.Second
	c.config.bloomFilterKey = "employees"
	c.config.bloomFilterCapacity = 100
	c.config.bloomFilterErrorRate = .01 // 1%

	if redisAddress, ok := envs["REDIS_ADDRESS"]; ok {
		c.config.address = redisAddress
	}
	if redisPort, ok := envs["REDIS_PORT"]; ok {
		c.config.port = redisPort
	}
	if redisPassword, ok := envs["REDIS_PASSWORD"]; ok {
		c.config.password = redisPassword
	}
	if redisDatabase, ok := envs["REDIS_DATABASE"]; ok {
		i, err := strconv.ParseInt(redisDatabase, 10, 64)
		if err == nil {
			c.config.database = int(i)
		}
	}
	if redisTimeout, ok := envs["REDIS_TIMEOUT"]; ok {
		i, _ := strconv.ParseInt(redisTimeout, 10, 64)
		c.config.timeout = time.Duration(i) * time.Second
	}
	if s, ok := envs["CACHE_READ_SET_TIME_TO_LIVE"]; ok {
		i, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		c.config.readSetTimeToLive = time.Second * time.Duration(i)
	}
	if s, ok := envs["CACHE_READ_SET_DISABLED"]; ok {
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		c.config.readSetDisabled = b
	}
	if s, ok := envs["CACHE_TIME_TO_LIVE"]; ok {
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		c.config.timeToLive = time.Duration(i) * time.Second
	}
	if s, ok := envs["CACHE_NOT_FOUND_TIME_TO_LIVE"]; ok {
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		c.config.notFoundTimeToLive = time.Duration(i) * time.Second
	}
	if s, ok := envs["CACHE_NOT_FOUND_ENABLED"]; ok {
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		c.config.notFoundEnabled = b
	}
	if s, ok := envs["CACHE_READ_IDLE_EXPIRE_ENABLED"]; ok {
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		c.config.idleReadExpireEnabled = b
	}
	if s, ok := envs["CACHE_BLOOM_FILTER_ENABLED"]; ok {
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		c.config.bloomFilterEnabled = b
	}
	if s, ok := envs["CACHE_BLOOM_FILTER_CAPACITY"]; ok {
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		c.config.bloomFilterCapacity = i
	}
	if s, ok := envs["CACHE_BLOOM_FILTER_ERROR_RATE"]; ok {
		e, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		c.config.bloomFilterErrorRate = e
	}
	if s, ok := envs["CACHE_BLOOM_FILTER_KEY"]; ok {
		c.config.bloomFilterKey = s
	}
	return nil
}

func (c *redisCache) Open(ctx context.Context) error {
	if c.opened {
		return nil
	}
	redisClient := redis.NewClient(&redis.Options{
		Addr: strings.TrimSuffix(
			net.JoinHostPort(c.config.address, c.config.port), ":"),
		Password: c.config.password,
		DB:       c.config.database,
	})
	if tracerProvider := c.TracerProvider(); tracerProvider != nil {
		if err := redisotel.InstrumentTracing(redisClient,
			redisotel.WithTracerProvider(tracerProvider)); err != nil {
			return err
		}
	}
	if meterProvider := c.MeterProvider(); meterProvider != nil {
		if err := redisotel.InstrumentMetrics(redisClient,
			redisotel.WithMeterProvider(meterProvider)); err != nil {
			return err
		}
	}
	meter := c.Meter(packageName)
	if err := createCounters(meter, c.Int64CounterHelper); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	if err := redisClient.Ping(ctx).Err(); err != nil {
		return err
	}
	_, err := redisClient.BFReserve(ctx, c.config.bloomFilterKey, c.config.bloomFilterErrorRate,
		c.config.bloomFilterCapacity).Result()
	if err != nil && err.Error() != "ERR item exists" {
		return err
	}
	c.Client = redisClient
	c.opened = true
	return nil
}

func (c *redisCache) Close(ctx context.Context) error {
	if !c.opened {
		return nil
	}
	c.opened = false
	if err := c.Client.Close(); err != nil {
		c.Error(ctx, "error while shutting down redis client",
			slog.String("error", err.Error()))
	}
	return nil
}

func (c *redisCache) Clear(ctx context.Context) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.clear")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	hashKeys := []string{
		c.config.hashKeyEmployees,
		c.config.hashKeySleeps,
	}
	if !c.config.readSetDisabled {
		hashKeys = append(hashKeys,
			c.config.hashKeyEmployeesReadSet,
			c.config.hashKeySleepsReadSet)
	}
	pipe := c.TxPipeline()
	for _, hashKey := range hashKeys {
		_ = pipe.Del(ctx, hashKey)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}

func (c *redisCache) EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error) {
	if !c.opened {
		return nil, ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.employee_read")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	field := fmt.Sprint(empNo)
	if c.config.notFoundEnabled {
		if c.config.bloomFilterEnabled {
			employeeFound, err := c.BFExists(ctx, c.config.bloomFilterKey, field).Result()
			if err != nil {
				span.RecordError(err)
				return nil, err
			}
			if !employeeFound {
				return nil, ErrEmployeeNotCached
			}
		}
		employeeFound, err := c.HExists(ctx, c.config.hashKeyEmployeesNotFound, field).Result()
		if err != nil {
			span.RecordError(err)
			return nil, err
		}
		if !employeeFound {
			return nil, ErrEmployeeNotCached
		}
	}
	var cmd *redis.StringCmd
	pipe := c.TxPipeline()
	if c.config.idleReadExpireEnabled {
		cmd = pipe.HGet(ctx, c.config.hashKeyEmployees, field)
		_ = pipe.HExpire(ctx, c.config.hashKeyEmployees, c.config.timeToLive, field)
	} else {
		cmd = pipe.HGet(ctx, c.config.hashKeyEmployees, field)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		if errors.Is(err, redis.Nil) {
			c.Int64CounterHelper.Add(ctx, CounterNameEmployeeMiss, 1)
			err = ErrEmployeeNotCached
			if !c.config.readSetDisabled {
				err = c.setEmployeeReadSet(ctx, field)
			}
		}
		span.RecordError(err)
		return nil, err
	}
	value, err := cmd.Result()
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	employee := &data.Employee{}
	if err := employee.UnmarshalBinary([]byte(value)); err != nil {
		return nil, err
	}
	c.Int64CounterHelper.Add(ctx, CounterNameEmployeeHit, 1)
	return employee, nil
}

func (c *redisCache) EmployeesRead(ctx context.Context, search data.EmployeeSearch) ([]*data.Employee, error) {
	if !c.opened {
		return nil, ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.employees_read")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	if err := validateEmployeeSearch(search); err != nil {
		span.RecordError(err)
		return nil, err
	}
	fields := make([]string, 0, len(search.EmpNos))
	for _, empNo := range search.EmpNos {
		fields = append(fields, fmt.Sprint(empNo))
	}
	var cmd *redis.SliceCmd
	pipe := c.TxPipeline()
	if !c.config.idleReadExpireEnabled {
		cmd = pipe.HMGet(ctx, c.config.hashKeyEmployees, fields...)
		_ = pipe.HExpire(ctx, c.config.hashKeyEmployees, c.config.timeToLive, fields...)
	} else {
		cmd = pipe.HMGet(ctx, c.config.hashKeyEmployees, fields...)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return nil, err
	}
	values, err := cmd.Result()
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	if len(values) != len(fields) {
		c.Int64CounterHelper.Add(ctx, CounterNameEmployeesMiss, 1)
		err = ErrEmployeeNotCached
		if !c.config.readSetDisabled {
			err = c.setEmployeeReadSet(ctx, fields...)
		}
		span.RecordError(err)
		return nil, err
	}
	employees := make([]*data.Employee, 0, len(values))
	for _, value := range values {
		s, ok := value.(string)
		if !ok {
			continue
		}
		employee := &data.Employee{}
		if err := employee.UnmarshalBinary([]byte(s)); err != nil {
			return nil, err
		}
		employees = append(employees, employee)
	}
	c.Int64CounterHelper.Add(ctx, CounterNameEmployeesHit, 1)
	return employees, nil
}

func (c *redisCache) EmployeesSet(ctx context.Context, s data.EmployeeSearch, employees ...*data.Employee) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.employees_set")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	fields := make([]string, 0, len(employees))
	employeesByEmpNo := make(map[string]string, len(employees))
	empNosFound := make(map[int64]struct{})
	for _, employee := range employees {
		e := employee.Clone()
		e.Cached = new(true)
		e.CacheSource = new(c.cacheSource)
		bytes, err := json.Marshal(e)
		if err != nil {
			span.RecordError(err)
			return err
		}
		field := fmt.Sprint(employee.EmpNo)
		fields = append(fields, field)
		employeesByEmpNo[field] = string(bytes)
		empNosFound[e.EmpNo] = struct{}{}
	}
	pipe := c.TxPipeline()
	_ = pipe.HSet(ctx, c.config.hashKeyEmployees, employeesByEmpNo)
	_ = pipe.HExpire(ctx, c.config.hashKeyEmployees, c.config.timeToLive, fields...)
	if !c.config.readSetDisabled {
		_ = pipe.HDel(ctx, c.config.hashKeyEmployeesReadSet, fields...)
	}
	if c.config.notFoundEnabled {
		_ = pipe.HDel(ctx, c.config.hashKeyEmployeesNotFound, fields...)
		if err := validateEmployeeSearch(s); err == nil {
			empNosNotFound := make(map[int64]string)
			fields := make([]string, 0)
			for _, empNo := range s.EmpNos {
				if _, ok := empNosFound[empNo]; ok {
					continue
				}
				empNosNotFound[empNo] = ""
				fields = append(fields, fmt.Sprint(empNo))
			}
			_ = pipe.HSet(ctx, c.config.hashKeyEmployeesNotFound, empNosNotFound)
			_ = pipe.HExpire(ctx, c.config.hashKeyEmployeesNotFound, c.config.notFoundTimeToLive, fields...)
		}
		if c.config.bloomFilterEnabled {
			for _, field := range fields {
				_ = pipe.BFAdd(ctx, c.config.bloomFilterKey, field)
			}
		}
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}

func (c *redisCache) EmployeesDelete(ctx context.Context, empNos ...int64) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.employees_delete")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	fields := make([]string, 0, len(empNos))
	for _, empNo := range empNos {
		fields = append(fields, fmt.Sprint(empNo))
	}
	pipe := c.TxPipeline()
	_ = pipe.HDel(ctx, c.config.hashKeyEmployees, fields...)
	if !c.config.readSetDisabled {
		_ = pipe.HDel(ctx, c.config.hashKeyEmployeesReadSet, fields...)
	}
	if c.config.notFoundEnabled {
		_ = pipe.HDel(ctx, c.config.hashKeyEmployeesNotFound, fields...)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}

func (c *redisCache) EmployeesSetNotFound(ctx context.Context, e ...int64) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.employees_set_not_found")
	defer span.End()
	if !c.config.notFoundEnabled {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	fields := make([]string, 0, len(e))
	empNos := make(map[string]string, len(e))
	for _, empNo := range e {
		field := fmt.Sprint(empNo)
		fields = append(fields, field)
		empNos[field] = ""
	}
	pipe := c.TxPipeline()
	_ = pipe.HSet(ctx, c.config.hashKeyEmployeesNotFound, empNos)
	_ = pipe.HExpire(ctx, c.config.hashKeyEmployeesNotFound, c.config.notFoundTimeToLive, fields...)
	_ = pipe.HDel(ctx, c.config.hashKeyEmployees, fields...)
	if !c.config.readSetDisabled {
		_ = pipe.HDel(ctx, c.config.hashKeyEmployeesReadSet, fields...)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}

func (c *redisCache) SleepRead(ctx context.Context, sleepId string) (*data.Sleep, error) {
	if !c.opened {
		return nil, ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.sleep_read")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	var cmd *redis.StringCmd
	pipe := c.TxPipeline()
	if !c.config.idleReadExpireEnabled {
		cmd = pipe.HGet(ctx, c.config.hashKeySleeps, sleepId)
		_ = pipe.HExpire(ctx, c.config.hashKeySleeps, c.config.timeToLive, sleepId)
	} else {
		cmd = pipe.HGet(ctx, c.config.hashKeySleeps, sleepId)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return nil, err
	}
	value, err := cmd.Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			c.Int64CounterHelper.Add(ctx, CounterNameSleepMiss, 1)
			err = ErrSleepNotCached
			if !c.config.readSetDisabled {
				err = c.setSleepReadSet(ctx, sleepId)
			}
		}
		span.RecordError(err)
		return nil, err
	}
	sleep := &data.Sleep{}
	if err := sleep.UnmarshalBinary([]byte(value)); err != nil {
		return nil, err
	}
	c.Int64CounterHelper.Add(ctx, CounterNameSleepHit, 1)
	return sleep, nil
}

func (c *redisCache) SleepSet(ctx context.Context, sleep *data.Sleep) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.sleeps_set")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	t := time.Now().Add(c.config.timeToLive).UnixNano()
	s := sleep.Clone()
	s.Cached = new(true)
	s.CacheSource = new(c.cacheSource)
	s.CacheExpiresAt = &t
	bytes, err := json.Marshal(s)
	if err != nil {
		span.RecordError(err)
		return err
	}
	pipe := c.TxPipeline()
	_ = pipe.HSet(ctx, c.config.hashKeySleeps, sleep.Id, string(bytes))
	_ = pipe.HExpire(ctx, c.config.hashKeySleeps, c.config.timeToLive, sleep.Id)
	if !c.config.readSetDisabled {
		_ = pipe.HDel(ctx, c.config.hashKeySleepsReadSet, sleep.Id)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}

func (c *redisCache) SleepsDelete(ctx context.Context, sleepIds ...string) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	ctx, span := c.Start(ctx, "cache.sleeps_delete")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, c.config.timeout)
	defer cancel()
	pipe := c.TxPipeline()
	_ = pipe.HDel(ctx, c.config.hashKeySleeps, sleepIds...)
	if !c.config.readSetDisabled {
		_ = pipe.HDel(ctx, c.config.hashKeySleepsReadSet, sleepIds...)
	}
	if err := pipeExec(ctx, pipe); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}
