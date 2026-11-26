package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkgcontext "github.com/antonio-alexander/go-blog-cache/internal/pkg/context"
	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
	pkgtracer "github.com/antonio-alexander/go-blog-cache/internal/pkg/tracer"
)

type client struct {
	pkglogger.Logger
	pkgtracer.Tracer
	pkgmetrics.Metrics
	config struct {
		host    string
		port    string
		timeout int64
	}
	address string
	opened  bool
	*http.Client
}

func NewClient(parameters ...any) interface {
	internal.Configurer
	internal.Opener
	Client
} {
	c := &client{
		Logger:  pkglogger.NewNull(),
		Metrics: pkgmetrics.NewNull(),
		Tracer:  pkgtracer.NewNull(),
		Client:  &http.Client{},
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

func (c *client) doRequest(ctx context.Context, method, uri string, item any) ([]byte, error) {
	var contentType string
	var contentLength int
	var body io.Reader

	switch d := item.(type) {
	case []byte:
		body = bytes.NewBuffer(d)
		contentLength = len(d)
		contentType = "application/json"
	case url.Values:
		switch method {
		default:
			uri = uri + "?" + d.Encode()
		case http.MethodPut, http.MethodPost, http.MethodPatch:
			body = strings.NewReader(d.Encode())
			contentType = "application/x-www-form-urlencoded"
			contentLength = len(d.Encode())
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, uri, body)
	if err != nil {
		return nil, err
	}
	request.Header.Add("Content-Type", contentType)
	request.Header.Add("Content-Length", strconv.Itoa(contentLength))
	request.Header.Add("Correlation-Id", pkgcontext.CorrelationIdFrom(ctx))
	c.PropagateTrace(ctx, request)
	response, err := c.Do(request)
	if err != nil {
		return nil, err
	}
	bytes, err := io.ReadAll(response.Body)
	defer func() {
		_ = response.Body.Close()
	}()
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	default:
		err := &pkgerrors.ErrorCommon{}
		if err := json.Unmarshal(bytes, err); err != nil {
			return nil, &pkgerrors.ErrorCommon{
				ErrorMessage: fmt.Sprintf("status code: %d; unknown error occurred: %s",
					response.StatusCode, string(bytes)),
				ErrorType: pkgerrors.ErrorTypeUnknown,
			}
		}
		return nil, err
	case http.StatusOK, http.StatusNoContent:
		return bytes, nil
	}

}

func (c *client) Configure(envs map[string]string) error {
	if host, ok := envs["CLIENT_HOST"]; ok {
		c.config.host = host
	}
	if port, ok := envs["CLIENT_PORT"]; ok {
		c.config.port = port
	}
	if timeout, ok := envs["CLIENT_TIMEOUT"]; ok {
		i, err := strconv.ParseInt(timeout, 10, 64)
		if err != nil {
			return err
		}
		c.config.timeout = i
	}
	return nil
}

func (c *client) Open(ctx context.Context) error {
	if c.opened {
		return nil
	}
	c.address = strings.TrimSuffix(fmt.Sprintf("http://%s",
		net.JoinHostPort(c.config.host, c.config.port)), ":")
	c.Timeout = time.Duration(c.config.timeout) * time.Second
	c.opened = true
	return nil
}

func (c *client) Close(ctx context.Context) error {
	if !c.opened {
		return nil
	}
	c.opened = false
	return nil
}

func (c *client) EmployeeCreate(ctx context.Context, employeePartial data.EmployeePartial) (*data.Employee, error) {
	if !c.opened {
		return nil, ErrClientNotOpened
	}
	ctx, span := c.Start(ctx, "client.employee_create")
	defer span.End()
	bytes, err := json.Marshal(&data.Request{
		EmployeePartial: employeePartial})
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	uri := c.address + data.RouteEmployees
	bytes, err = c.doRequest(ctx, http.MethodPut, uri, bytes)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	response := &data.Response{}
	if err := json.Unmarshal(bytes, response); err != nil {
		span.RecordError(err)
		return nil, err
	}
	return response.Employee, nil
}

func (c *client) EmployeeRead(ctx context.Context, empNo int64) (*data.Employee, error) {
	if !c.opened {
		return nil, ErrClientNotOpened
	}
	ctx, span := c.Start(ctx, "client.employee_read")
	defer span.End()
	uri := fmt.Sprintf(c.address+data.RouteEmployeesEmpNof, empNo)
	bytes, err := c.doRequest(ctx, http.MethodGet, uri, nil)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	response := &data.Response{}
	if err := json.Unmarshal(bytes, response); err != nil {
		span.RecordError(err)
		return nil, err
	}
	return response.Employee, nil
}

func (c *client) EmployeesSearch(ctx context.Context, search data.EmployeeSearch) ([]*data.Employee, error) {
	if !c.opened {
		return nil, ErrClientNotOpened
	}
	ctx, span := c.Start(ctx, "client.employee_search")
	defer span.End()
	params := search.ToParams()
	uri := c.address + data.RouteEmployeesSearch
	bytes, err := c.doRequest(ctx, http.MethodGet, uri, params)
	if err != nil {
		return nil, err
	}
	response := &data.Response{}
	if err := json.Unmarshal(bytes, response); err != nil {
		return nil, err
	}
	return response.Employees, nil
}

func (c *client) EmployeeUpdate(ctx context.Context, empNo int64, employeePartial data.EmployeePartial) (*data.Employee, error) {
	if !c.opened {
		return nil, ErrClientNotOpened
	}
	ctx, span := c.Start(ctx, "client.employee_update")
	defer span.End()
	bytes, err := json.Marshal(&data.Request{EmployeePartial: employeePartial})
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	uri := fmt.Sprintf(c.address+data.RouteEmployeesEmpNof, empNo)
	bytes, err = c.doRequest(ctx, http.MethodPost, uri, bytes)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	response := &data.Response{}
	if err := json.Unmarshal(bytes, response); err != nil {
		span.RecordError(err)
		return nil, err
	}
	return response.Employee, nil
}

func (c *client) EmployeeDelete(ctx context.Context, empNo int64) error {
	if !c.opened {
		return ErrClientNotOpened
	}
	ctx, span := c.Start(ctx, "client.employee_delete")
	defer span.End()
	uri := fmt.Sprintf(c.address+data.RouteEmployeesEmpNof, empNo)
	if _, err := c.doRequest(ctx, http.MethodDelete, uri, nil); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}

func (c *client) Sleep(ctx context.Context, s data.Sleep) (*data.Sleep, error) {
	if !c.opened {
		return nil, ErrClientNotOpened
	}
	ctx, span := c.Start(ctx, "client.sleep")
	defer span.End()
	bytes, err := json.Marshal(&s)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	uri := c.address + data.RouteSleep
	bytes, err = c.doRequest(ctx, http.MethodPost, uri, bytes)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	sleep := &data.Sleep{}
	if err := json.Unmarshal(bytes, sleep); err != nil {
		span.RecordError(err)
		return nil, err
	}
	return sleep, nil
}

func (c *client) CacheClear(ctx context.Context) error {
	if !c.opened {
		return ErrClientNotOpened
	}
	ctx, span := c.Start(ctx, "client.cache_clear")
	defer span.End()
	uri := c.address + data.RouteCache
	if _, err := c.doRequest(ctx, http.MethodDelete, uri, nil); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}
