package sql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
	pkgtracer "github.com/antonio-alexander/go-blog-cache/internal/pkg/tracer"

	"github.com/XSAM/otelsql"
	_ "github.com/go-sql-driver/mysql" //import for driver support
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
	"go.opentelemetry.io/otel/trace"
)

type MySql struct {
	sync.RWMutex
	pkglogger.Logger
	pkgtracer.Tracer
	pkgmetrics.Metrics
	config struct {
		Hostname        string
		Port            string
		Username        string
		Password        string
		Database        string
		ConnectTimeout  time.Duration
		QueryTimeout    time.Duration
		ConnMaxLifetime time.Duration
		ConnMaxIdleTime time.Duration
		ParseTime       bool
		MaxOpenConns    int
		MaxIdleConns    int
		Table           string
	}
	*sql.DB
	metricRegistration metric.Registration
	opened             bool
}

var _ interface {
	internal.Opener
	internal.Closer
	internal.Configurer
	Sql
} = &MySql{}

func NewMySql(parameters ...any) *MySql {
	m := &MySql{
		Logger:  pkglogger.NewNull(),
		Metrics: pkgmetrics.NewNull(),
		Tracer:  pkgtracer.NewNull(),
	}
	for _, parameter := range parameters {
		switch v := parameter.(type) {
		case pkgmetrics.Metrics:
			m.Metrics = v
		case pkgtracer.Tracer:
			m.Tracer = v
		case pkglogger.Logger:
			m.Logger = v
		}
	}
	m.config.Table = defaultTableEmployees
	return m
}

func (s *MySql) Start(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, pkgtracer.Span) {
	opts = append(opts, trace.WithAttributes(attribute.String("package_name", "sql")))
	return s.Tracer.Start(ctx, spanName, opts...)
}

func (s *MySql) Configure(envs map[string]string) error {
	s.config.ConnectTimeout = 10 * time.Second
	s.config.QueryTimeout = 10 * time.Second
	s.config.ConnMaxLifetime = time.Minute
	s.config.ConnMaxIdleTime = 2 * time.Minute
	s.config.MaxOpenConns = 5
	s.config.MaxIdleConns = 5

	if databaseHost := envs["DATABASE_HOST"]; databaseHost != "" {
		s.config.Hostname = databaseHost
	}
	if databasePort := envs["DATABASE_PORT"]; databasePort != "" {
		s.config.Port = databasePort
	}
	if database := envs["DATABASE_NAME"]; database != "" {
		s.config.Database = database
	}
	if username := envs["DATABASE_USER"]; username != "" {
		s.config.Username = username
	}
	if password := envs["DATABASE_PASSWORD"]; password != "" {
		s.config.Password = password
	}
	if queryTimeout, ok := envs["DATABASE_QUERY_TIMEOUT"]; ok {
		i, err := strconv.ParseInt(queryTimeout, 10, 64)
		if err == nil {
			s.config.QueryTimeout = time.Duration(i) * time.Second
		}
	}
	if parseTime, ok := envs["DATABASE_PARSE_TIME"]; ok {
		b, err := strconv.ParseBool(parseTime)
		if err == nil {
			s.config.ParseTime = b
		}
	}
	if maxConns, ok := envs["DATABASE_MAX_OPEN_CONNS"]; ok {
		i, err := strconv.Atoi(maxConns)
		if err == nil {
			s.config.MaxOpenConns = i
		}
	}
	if maxIdleConns, ok := envs["DATABASE_MAX_IDLE_CONNS"]; ok {
		i, err := strconv.Atoi(maxIdleConns)
		if err == nil {
			s.config.MaxIdleConns = i
		}
	}
	if connMaxLifetime, ok := envs["DATABASE_CONN_MAX_LIFETIME"]; ok {
		i, err := strconv.Atoi(connMaxLifetime)
		if err == nil {
			s.config.ConnMaxLifetime = time.Duration(i) * time.Minute
		}
	}
	if connMaxIdleTime, ok := envs["DATABASE_CONN_MAX_IDLE_TIME"]; ok {
		i, err := strconv.Atoi(connMaxIdleTime)
		if err == nil {
			s.config.ConnMaxIdleTime = time.Duration(i) * time.Minute
		}
	}
	return nil
}

func (s *MySql) Open(ctx context.Context) error {
	if s.opened {
		return nil
	}
	opts := []otelsql.Option{
		otelsql.WithAttributes(semconv.DBSystemMySQL),
		otelsql.WithSpanOptions(otelsql.SpanOptions{Ping: false}),
	}
	if meterProvider := s.MeterProvider(); meterProvider != nil {
		opts = append(opts, otelsql.WithMeterProvider(meterProvider))
	}
	if tracerProvider := s.TracerProvider(); tracerProvider != nil {
		opts = append(opts, otelsql.WithTracerProvider(tracerProvider))
	}
	dataSourceName := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=%t",
		s.config.Username, s.config.Password, s.config.Hostname,
		s.config.Port, s.config.Database, s.config.ParseTime)
	db, err := otelsql.Open("mysql", dataSourceName, opts...)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(s.config.MaxOpenConns)
	db.SetMaxIdleConns(s.config.MaxIdleConns)
	db.SetConnMaxIdleTime(s.config.ConnMaxIdleTime)
	db.SetConnMaxLifetime(s.config.ConnMaxLifetime)
	metricRegistration, err := otelsql.RegisterDBStatsMetrics(db)
	if err != nil {
		return err
	}
	if err := db.Ping(); err != nil {
		return err
	}
	s.metricRegistration, s.DB = metricRegistration, db
	s.opened = true
	return nil
}

func (s *MySql) Close(ctx context.Context) error {
	if !s.opened {
		return nil
	}
	if err := s.metricRegistration.Unregister(); err != nil {
		s.Error(ctx, "unable to unregister sql metrics",
			slog.String("error", err.Error()))
	}
	if err := s.DB.Close(); err != nil {
		s.Error(ctx, "unable to close sql",
			slog.String("error", err.Error()))
	}
	return nil
}

func (s *MySql) EmployeeCreate(ctx context.Context, employeePartial data.EmployeePartial) (*data.Employee, error) {
	var columns, values []string
	var args []any

	if !s.opened {
		return nil, ErrSqlNotOpened
	}
	ctx, span := s.Start(ctx, "sql.employee_create")
	defer span.End()
	if employeePartial.BirthDate != nil {
		args = append(args, time.Unix(*employeePartial.BirthDate, 0))
		columns = append(columns, "birth_date")
		values = append(values, "?")
	}
	if employeePartial.FirstName != nil {
		args = append(args, employeePartial.FirstName)
		columns = append(columns, "first_name")
		values = append(values, "?")
	}
	if employeePartial.LastName != nil {
		args = append(args, employeePartial.LastName)
		columns = append(columns, "last_name")
		values = append(values, "?")
	}
	if employeePartial.Gender != nil {
		args = append(args, employeePartial.Gender)
		columns = append(columns, "gender")
		values = append(values, "?")
	}
	if employeePartial.HireDate != nil {
		args = append(args, time.Unix(*employeePartial.HireDate, 0))
		columns = append(columns, "hire_date")
		values = append(values, "?")
	}
	empNo, err := findEmpNo(ctx, s.DB, s.config.Table)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	args = append(args, empNo)
	columns = append(columns, "emp_no")
	values = append(values, "?")
	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", s.config.Table,
		strings.Join(columns, ","), strings.Join(values, ","))
	if _, err := s.ExecContext(ctx, query, args...); err != nil {
		span.RecordError(err)
		return nil, err
	}
	employee, err := s.EmployeeRead(ctx, empNo)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	return employee, nil
}

func (s *MySql) EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error) {
	if !s.opened {
		return nil, ErrSqlNotOpened
	}
	ctx, span := s.Start(ctx, "sql.employee_read")
	defer span.End()
	query := fmt.Sprintf(`SELECT emp_no, birth_date, first_name, last_name,
		gender, hire_date FROM %s WHERE emp_no = ?;`,
		s.config.Table)
	row := s.QueryRowContext(ctx, query, empNo)
	employee, err := employeeScan(row.Scan)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrEmployeeNotFound
		}
		span.RecordError(err)
		return nil, err
	}
	return employee, nil
}

func (s *MySql) EmployeesSearch(ctx context.Context, search data.EmployeeSearch) ([]*data.Employee, error) {
	var employees []*data.Employee

	if !s.opened {
		return nil, ErrSqlNotOpened
	}
	ctx, span := s.Start(ctx, "sql.employees_search")
	defer span.End()
	criteria, args := employeeCriteria(search)
	query := fmt.Sprintf(`SELECT emp_no, birth_date, first_name, last_name,
		gender, hire_date FROM %s %s;`,
		s.config.Table, criteria)
	rows, err := s.QueryContext(ctx, query, args...)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	for rows.Next() {
		employee, err := employeeScan(rows.Scan)
		if err != nil {
			span.RecordError(err)
			return nil, err
		}
		employees = append(employees, employee)
	}
	if len(employees) <= 0 {
		err = ErrEmployeeSearchNotFound
		span.RecordError(err)
		return nil, err
	}
	return employees, nil
}

func (s *MySql) EmployeeUpdate(ctx context.Context, empNo int64, employeePartial data.EmployeePartial) (*data.Employee, error) {
	var updates []string
	var args []any

	if !s.opened {
		return nil, ErrSqlNotOpened
	}
	ctx, span := s.Start(ctx, "sql.employee_update")
	defer span.End()
	if employeePartial.BirthDate != nil {
		args = append(args, time.Unix(*employeePartial.BirthDate, 0))
		updates = append(updates, "birth_date = ?")
	}
	if employeePartial.FirstName != nil {
		args = append(args, employeePartial.FirstName)
		updates = append(updates, "first_name = ?")
	}
	if employeePartial.LastName != nil {
		args = append(args, employeePartial.LastName)
		updates = append(updates, "last_name = ?")
	}
	if employeePartial.Gender != nil {
		args = append(args, employeePartial.Gender)
		updates = append(updates, "gender =  ?")
	}
	if employeePartial.HireDate != nil {
		args = append(args, time.Unix(*employeePartial.HireDate, 0))
		updates = append(updates, "hire_date = ?")
	}
	query := fmt.Sprintf("UPDATE %s SET %s WHERE emp_no = ?", s.config.Table,
		strings.Join(updates, ","))
	args = append(args, empNo)
	if _, err := s.ExecContext(ctx, query, args...); err != nil {
		span.RecordError(err)
		return nil, err
	}
	employee, err := s.EmployeeRead(ctx, empNo)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	return employee, nil
}

func (s *MySql) EmployeeDelete(ctx context.Context, empNo int64) error {
	if !s.opened {
		return ErrSqlNotOpened
	}
	ctx, span := s.Start(ctx, "sql.employee_delete")
	defer span.End()
	query := fmt.Sprintf(`DELETE FROM %s WHERE emp_no = ?;`,
		s.config.Table)
	result, err := s.ExecContext(ctx, query, empNo)
	if err != nil {
		span.RecordError(err)
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		span.RecordError(err)
		return err
	}
	if n == 0 {
		err = ErrEmployeeNotFound
		span.RecordError(err)
		return err
	}
	return nil
}

func (s *MySql) Sleep(ctx context.Context, sleep data.Sleep) (*data.Sleep, error) {
	if !s.opened {
		return nil, ErrSqlNotOpened
	}
	ctx, span := s.Start(ctx, "sql.sleep")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, s.config.QueryTimeout)
	defer cancel()
	query := "DO SLEEP(?);"
	if _, err := s.ExecContext(ctx, query, sleep.Duration); err != nil {
		span.RecordError(err)
		return nil, err
	}
	return &sleep, nil
}
