package sql

import (
	"context"

	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
)

var (
	ErrSqlNotOpened           = pkgerrors.Must(pkgerrors.New("sql not oepened"))
	ErrEmployeeNotFound       = pkgerrors.Must(pkgerrors.New("employee not found", pkgerrors.ErrorTypeNotFound))
	ErrEmployeeSearchNotFound = pkgerrors.Must(pkgerrors.New("employee search not found", pkgerrors.ErrorTypeNotFound))
)

const defaultTableEmployees = "employees"

type Sql interface {
	EmployeeCreate(ctx context.Context, employeePartial data.EmployeePartial) (*data.Employee, error)
	EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error)
	EmployeesSearch(ctx context.Context, search data.EmployeeSearch) ([]*data.Employee, error)
	EmployeeUpdate(ctx context.Context, empNo int64, employeePartial data.EmployeePartial) (*data.Employee, error)
	EmployeeDelete(ctx context.Context, empNo int64) error

	Sleep(ctx context.Context, sleep data.Sleep) (*data.Sleep, error)
}
