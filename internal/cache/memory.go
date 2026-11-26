package cache

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"
	"github.com/bits-and-blooms/bloom"

	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
	pkgtracer "github.com/antonio-alexander/go-blog-cache/internal/pkg/tracer"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type memoryCache struct {
	sync.WaitGroup
	pkglogger.Logger
	pkgtracer.Tracer
	pkgmetrics.Metrics
	*pkgmetrics.Int64CounterHelper
	config struct {
		evictionInterval      time.Duration
		timeToLive            time.Duration
		readSetDisabled       bool
		readSetTimeToLive     time.Duration
		notFoundEnabled       bool
		notFoundTimeToLive    time.Duration
		idleReadExpireEnabled bool
		bloomFilterEnabled    bool
		bloomFilterCapacity   uint
		bloomFilterErrorRate  float64
	}
	ctx       context.Context
	ctxCancel context.CancelFunc
	employees struct {
		sync.RWMutex
		data        map[int64]*data.Employee //map[emp_no]employee
		readSet     map[int64]int64          //map[emp_no]expires_at
		notFound    map[int64]int64          //map[emp_no]expires_at
		bloomFilter *bloom.BloomFilter
	}
	sleeps struct {
		sync.RWMutex
		data    map[string]*data.Sleep //map[sleep_id]sleep
		readSet map[string]int64       //map[sleep_id]expires_at
	}
	cacheSource string
	opened      bool
}

func NewMemory(parameters ...any) interface {
	internal.Configurer
	internal.Opener
	internal.Clearer
	Cache
} {
	c := &memoryCache{
		Logger:             pkglogger.NewNull(),
		Metrics:            pkgmetrics.NewNull(),
		Tracer:             pkgtracer.NewNull(),
		Int64CounterHelper: pkgmetrics.NewInt64CounterHelper(),
		cacheSource:        "memory",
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
	c.employees.data = make(map[int64]*data.Employee)
	c.employees.readSet = make(map[int64]int64)
	c.employees.notFound = make(map[int64]int64)
	c.sleeps.data = make(map[string]*data.Sleep)
	c.sleeps.readSet = make(map[string]int64)
	return c
}

func (c *memoryCache) employeeRead(empNo int64) (*data.Employee, error) {
	employee, err := func() (*data.Employee, error) {
		if c.config.idleReadExpireEnabled {
			c.employees.Lock()
			defer c.employees.Unlock()
		} else {
			c.employees.RLock()
			defer c.employees.RUnlock()
		}
		if c.config.notFoundEnabled {
			if c.config.bloomFilterEnabled {
				if !c.employees.bloomFilter.TestString(fmt.Sprint(empNo)) {
					return nil, ErrEmployeeNotFoundCached
				}
			}
			expiresAt, notFound := c.employees.notFound[empNo]
			if notFound && !hasExpired(expiresAt) {
				return nil, ErrEmployeeNotFoundCached
			}
		}
		employee, ok := c.employees.data[empNo]
		if !ok && !hasExpired(*employee.CacheExpiresAt) {
			return nil, ErrEmployeeNotCached
		}
		if c.config.idleReadExpireEnabled {
			t := time.Now().Add(c.config.timeToLive).UnixNano()
			employee.CacheExpiresAt = new(t)
		}
		return employee.Clone(), nil
	}()
	if err != nil {
		return nil, err
	}
	return employee, nil
}

func (c *memoryCache) launchEmployeeEviction() {
	evictFx := func() {
		c.employees.Lock()
		defer c.employees.Unlock()
		for empNo, employee := range c.employees.data {
			if employee.CacheExpiresAt != nil &&
				!hasExpired(*employee.CacheExpiresAt) {
				continue
			}
			delete(c.employees.data, empNo)
			if !c.config.readSetDisabled {
				delete(c.employees.readSet, empNo)
			}
		}
		if c.config.notFoundEnabled {
			for empNo, expiresAt := range c.employees.notFound {
				if hasExpired(expiresAt) {
					delete(c.employees.notFound, empNo)
				}
			}
		}
	}
	started := make(chan struct{})
	c.Go(func() {
		tEvict := time.NewTicker(c.config.evictionInterval)
		defer tEvict.Stop()
		close(started)
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-tEvict.C:
				evictFx()
			}
		}
	})
	<-started
}

func (c *memoryCache) launchSleepEviction() {
	evictFx := func() {
		c.sleeps.Lock()
		defer c.sleeps.Unlock()
		for sleepId, sleep := range c.sleeps.data {
			if !sleep.HasExpired() {
				continue
			}
			delete(c.sleeps.data, sleepId)
			if !c.config.readSetDisabled {
				delete(c.sleeps.readSet, sleepId)
			}
		}
	}
	started := make(chan struct{})
	c.Go(func() {
		tEvict := time.NewTicker(c.config.evictionInterval)
		defer tEvict.Stop()
		close(started)
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-tEvict.C:
				evictFx()
			}
		}
	})
	<-started
}

func (c *memoryCache) Start(ctx context.Context, spanName string,
	opts ...trace.SpanStartOption) (context.Context, pkgtracer.Span) {
	opts = append(opts, trace.WithAttributes(
		attribute.String("cache_type", "memory"),
		attribute.String("package_name", "cache")))
	return c.Tracer.Start(ctx, spanName, opts...)
}

func (c *memoryCache) Configure(envs map[string]string) error {
	//set default configuration
	c.config.evictionInterval = time.Second
	c.config.timeToLive = 2 * time.Second
	c.config.readSetTimeToLive = time.Second
	c.config.bloomFilterCapacity = 100
	c.config.bloomFilterErrorRate = .01 // 1%

	if s, ok := envs["CACHE_READ_SET_TIME_TO_LIVE"]; ok {
		readSetTimeToLive, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		c.config.readSetTimeToLive = time.Second * time.Duration(readSetTimeToLive)
	}
	if readSetDisabled, ok := envs["CACHE_READ_SET_DISABLED"]; ok {
		b, err := strconv.ParseBool(readSetDisabled)
		if err != nil {
			return err
		}
		c.config.readSetDisabled = b
	}
	if s, ok := envs["CACHE_EVICTION_INTERVAL"]; ok {
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		c.config.evictionInterval = time.Duration(i) * time.Second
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
		i, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		c.config.bloomFilterCapacity = uint(i)
	}
	if s, ok := envs["CACHE_BLOOM_FILTER_ERROR_RATE"]; ok {
		e, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		c.config.bloomFilterErrorRate = e
	}
	return nil
}

func (c *memoryCache) Open(ctx context.Context) error {
	if c.opened {
		return nil
	}
	meter := c.Meter(packageName)
	if err := createCounters(meter, c.Int64CounterHelper); err != nil {
		return err
	}
	if c.config.bloomFilterEnabled {
		func() {
			c.employees.Lock()
			defer c.employees.Unlock()
			c.employees.bloomFilter = bloom.NewWithEstimates(
				c.config.bloomFilterCapacity, c.config.bloomFilterErrorRate)
		}()
	}
	c.ctx, c.ctxCancel = context.WithCancel(ctx)
	c.launchEmployeeEviction()
	c.launchSleepEviction()
	c.opened = true
	return nil
}

func (c *memoryCache) Close(ctx context.Context) error {
	if !c.opened {
		return nil
	}
	c.ctxCancel()
	c.Wait()
	c.opened = false
	return nil
}

func (c *memoryCache) Clear(ctx context.Context) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	func() {
		c.employees.Lock()
		defer c.employees.Unlock()
		clear(c.employees.data)
		if !c.config.readSetDisabled {
			clear(c.employees.readSet)
		}
		if c.config.notFoundEnabled {
			clear(c.employees.notFound)
		}
	}()
	func() {
		c.sleeps.Lock()
		defer c.sleeps.Unlock()
		clear(c.sleeps.data)
		if !c.config.readSetDisabled {
			clear(c.sleeps.readSet)
		}
	}()
	return nil
}

func (c *memoryCache) EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error) {
	if !c.opened {
		return nil, ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.employee_read")
	defer span.End()
	employee, err := c.employeeRead(empNo)
	if err != nil {
		if errors.Is(err, ErrEmployeeNotCached) {
			c.Int64CounterHelper.Add(ctx, CounterNameEmployeeMiss, 1)
			if !c.config.readSetDisabled {
				c.employees.Lock()
				defer c.employees.Unlock()
				t := time.Now().Add(c.config.readSetTimeToLive).UnixNano()
				expiresAt, ok := c.employees.readSet[empNo]
				if ok && !hasExpired(expiresAt) {
					return nil, ErrEmployeeReadAlreadySet
				}
				c.employees.readSet[empNo] = t
				return nil, ErrEmployeeReadSet
			}
		}
		return nil, err
	}
	c.Int64CounterHelper.Add(ctx, CounterNameEmployeeHit, 1)
	return employee, nil
}

func (c *memoryCache) EmployeesRead(ctx context.Context, search data.EmployeeSearch) ([]*data.Employee, error) {
	if !c.opened {
		return nil, ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.employees_read")
	defer span.End()
	if err := validateEmployeeSearch(search); err != nil {
		return nil, err
	}
	empNos := append([]int64(nil), search.EmpNos...)
	slices.Sort(empNos)
	empNos = slices.Compact(empNos)
	employees := make([]*data.Employee, 0, len(empNos))
	for _, empNo := range empNos {
		employee, err := c.employeeRead(empNo)
		if err != nil {
			if errors.Is(err, ErrEmployeeNotCached) {
				c.Int64CounterHelper.Add(ctx, CounterNameEmployeesMiss, 1)
				if !c.config.readSetDisabled {
					c.employees.Lock()
					defer c.employees.Unlock()
					readSet := false
					t := time.Now().Add(c.config.readSetTimeToLive).UnixNano()
					for _, empNo := range empNos {
						expiresAt, ok := c.employees.readSet[empNo]
						if ok && !hasExpired(expiresAt) {
							continue
						}
						c.employees.readSet[empNo] = t
						readSet = true
					}
					if readSet {
						return nil, ErrEmployeeReadSet
					}
					return nil, ErrEmployeeReadAlreadySet
				}
			}
			return nil, err
		}
		employees = append(employees, employee)
	}
	c.Int64CounterHelper.Add(ctx, CounterNameEmployeesHit, 1)
	return employees, nil
}

func (c *memoryCache) EmployeesSet(ctx context.Context, s data.EmployeeSearch, employees ...*data.Employee) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.employees_set")
	defer span.End()
	t := time.Now().Add(c.config.timeToLive).UnixNano()
	empNosFound := make(map[int64]struct{})
	if err := func() error {
		c.employees.Lock()
		defer c.employees.Unlock()
		for _, employee := range employees {
			e := employee.Clone()
			e.Cached = new(true)
			e.CacheSource = new(c.cacheSource)
			e.CacheExpiresAt = new(t)
			c.employees.data[e.EmpNo] = e
			if !c.config.readSetDisabled {
				delete(c.employees.readSet, e.EmpNo)
			}
			if c.config.notFoundEnabled {
				delete(c.employees.notFound, e.EmpNo)
				if c.config.bloomFilterEnabled {
					c.employees.bloomFilter.AddString(e.GetId())
				}
			}
			empNosFound[employee.EmpNo] = struct{}{}
		}
		return nil
	}(); err != nil {
		return err
	}
	if c.config.notFoundEnabled {
		if err := validateEmployeeSearch(s); err == nil {
			t := time.Now().Add(c.config.notFoundTimeToLive).UnixNano()
			func() {
				c.employees.Lock()
				defer c.employees.Unlock()
				for _, empNo := range s.EmpNos {
					if _, ok := empNosFound[empNo]; ok {
						continue
					}
					c.employees.notFound[empNo] = t
				}
			}()
		}
	}
	return nil
}

func (c *memoryCache) EmployeesSetNotFound(ctx context.Context, empNos ...int64) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.employees_set_not_found")
	defer span.End()
	if !c.config.notFoundEnabled {
		return nil
	}
	t := time.Now().Add(c.config.notFoundTimeToLive).UnixNano()
	func() {
		c.employees.Lock()
		defer c.employees.Unlock()
		for _, empNo := range empNos {
			c.employees.notFound[empNo] = t
		}
	}()
	return nil
}

func (c *memoryCache) EmployeesDelete(ctx context.Context, empNos ...int64) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.employees_delete")
	defer span.End()
	func() {
		c.employees.Lock()
		defer c.employees.Unlock()
		for _, empNo := range empNos {
			delete(c.employees.data, empNo)
			if !c.config.readSetDisabled {
				delete(c.employees.readSet, empNo)
			}
		}
	}()
	return nil
}

func (c *memoryCache) SleepRead(ctx context.Context, sleepId string) (*data.Sleep, error) {
	if !c.opened {
		return nil, ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.sleep_read")
	defer span.End()
	sleep, err := func() (*data.Sleep, error) {
		c.sleeps.RLock()
		defer c.sleeps.RUnlock()
		sleep, ok := c.sleeps.data[sleepId]
		if !ok {
			return nil, ErrEmployeeNotCached
		}
		return sleep.Clone(), nil
	}()
	if err != nil {
		if errors.Is(err, ErrEmployeeNotCached) {
			c.Int64CounterHelper.Add(ctx, CounterNameSleepMiss, 1)
			if !c.config.readSetDisabled {
				c.sleeps.Lock()
				defer c.sleeps.Unlock()
				t := time.Now().Add(c.config.readSetTimeToLive).UnixNano()
				expiresAt, ok := c.sleeps.readSet[sleepId]
				if ok && !hasExpired(expiresAt) {
					return nil, ErrSleepReadAlreadySet
				}
				c.sleeps.readSet[sleepId] = t
				return nil, ErrSleepReadSet
			}
		}
		return nil, err
	}
	c.Int64CounterHelper.Add(ctx, CounterNameSleepHit, 1)
	return sleep, nil
}

func (c *memoryCache) SleepSet(ctx context.Context, sleep *data.Sleep) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.sleep_set")
	defer span.End()
	c.sleeps.Lock()
	defer c.sleeps.Unlock()
	c.sleeps.data[sleep.Id] = sleep.Clone()
	if !c.config.readSetDisabled {
		delete(c.sleeps.readSet, sleep.Id)
	}
	return nil
}

func (c *memoryCache) SleepsDelete(ctx context.Context, sleepIds ...string) error {
	if !c.opened {
		return ErrCacheNotOpened
	}
	_, span := c.Start(ctx, "cache.sleeps_delete")
	defer span.End()
	func() {
		c.sleeps.Lock()
		defer c.sleeps.Unlock()
		for _, sleepId := range sleepIds {
			delete(c.sleeps.data, sleepId)
			if !c.config.readSetDisabled {
				delete(c.sleeps.readSet, sleepId)
			}
		}
	}()
	return nil
}
