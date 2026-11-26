package cache

import (
	"context"

	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
)

const packageName string = "github.com/antonio-alexander/go-blog-observability/internal/cache"

var (
	ErrCacheNotOpened            = pkgerrors.Must(pkgerrors.New("cache not oepened"))
	ErrEmployeeNotCached         = pkgerrors.Must(pkgerrors.New("employee not cached", pkgerrors.ErrorTypeNotCached))
	ErrEmployeeNotFoundCached    = pkgerrors.Must(pkgerrors.New("employee not found, cached", pkgerrors.ErrorTypeNotFoundCached))
	ErrEmployeesNotCached        = pkgerrors.Must(pkgerrors.New("employees not cached", pkgerrors.ErrorTypeNotCached))
	ErrEmployeeReadSet           = pkgerrors.Must(pkgerrors.New("employee not cached, read set", pkgerrors.ErrorTypeNotCachedReadSet))
	ErrEmployeeReadAlreadySet    = pkgerrors.Must(pkgerrors.New("employee not cached, read already set", pkgerrors.ErrorTypeNotCachedReadAlreadySet))
	ErrEmployeesSearchSet        = pkgerrors.Must(pkgerrors.New("employees search not cached, read set", pkgerrors.ErrorTypeNotCachedReadSet))
	ErrEmployeesSearchAlreadySet = pkgerrors.Must(pkgerrors.New("employees search not cached, read already set", pkgerrors.ErrorTypeNotCachedReadAlreadySet))
	ErrSleepNotCached            = pkgerrors.Must(pkgerrors.New("sleep not cached", pkgerrors.ErrorTypeNotCached))
	ErrSleepReadSet              = pkgerrors.Must(pkgerrors.New("sleep not cached, read set", pkgerrors.ErrorTypeNotCachedReadSet))
	ErrSleepReadAlreadySet       = pkgerrors.Must(pkgerrors.New("sleep not cached, read already set", pkgerrors.ErrorTypeNotCachedReadAlreadySet))
)

type Cache interface {
	EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error)
	EmployeesRead(ctx context.Context, search data.EmployeeSearch) ([]*data.Employee, error)
	EmployeesSet(ctx context.Context, search data.EmployeeSearch, employees ...*data.Employee) error
	EmployeesDelete(ctx context.Context, empNos ...int64) error
	EmployeesSetNotFound(ctx context.Context, empNos ...int64) error
	// TODO: add method to rebuild the filter

	SleepRead(ctx context.Context, sleepId string) (*data.Sleep, error)
	SleepSet(ctx context.Context, sleep *data.Sleep) error
	SleepsDelete(ctx context.Context, sleepIds ...string) error
}
