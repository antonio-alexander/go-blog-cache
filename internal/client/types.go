package client

import (
	"context"

	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
)

var ErrClientNotOpened = pkgerrors.Must(pkgerrors.New("client not opened"))

type Client interface {
	EmployeeCreate(ctx context.Context,
		employeePartial data.EmployeePartial) (*data.Employee, error)
	EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error)
	EmployeesSearch(ctx context.Context,
		search data.EmployeeSearch) ([]*data.Employee, error)
	EmployeeUpdate(ctx context.Context, empNo int64,
		employeePartial data.EmployeePartial) (*data.Employee, error)
	EmployeeDelete(ctx context.Context, empNo int64) error

	Sleep(ctx context.Context, sleep data.Sleep) (*data.Sleep, error)

	CacheClear(ctx context.Context) error
}
