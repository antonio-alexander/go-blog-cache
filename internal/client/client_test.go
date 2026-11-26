package client_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/antonio-alexander/go-blog-cache/internal"
	"github.com/antonio-alexander/go-blog-cache/internal/cache"
	"github.com/antonio-alexander/go-blog-cache/internal/client"
	"github.com/antonio-alexander/go-blog-cache/internal/data"
	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"

	"github.com/stretchr/testify/assert"
)

var (
	envs = map[string]string{
		//client
		"CLIENT_HOST":     "localhost",
		"CLIENT_PORT":     "8080",
		"CLIENT_PROTOCOL": "http",
		"CLIENT_TIMEOUT":  "10",
	}
)

func init() {
	for _, env := range os.Environ() {
		if s := strings.Split(env, "="); len(s) > 1 {
			envs[s[0]] = strings.Join(s[1:], "=")
		}
	}
}

type clientTest struct {
	client interface {
		internal.Opener
		internal.Configurer
	}
	client.Client
}

func newClientTest(cacheType string) *clientTest {
	var c interface {
		internal.Opener
		internal.Configurer
		internal.Clearer
		cache.Cache
	}

	logger := pkglogger.NewSlog
	client := client.NewClient(c, logger)
	return &clientTest{
		Client: client,
	}
}

func (c *clientTest) Configure(envs map[string]string) error {
	if err := c.client.Configure(envs); err != nil {
		return err
	}
	return nil
}

func (c *clientTest) Open(ctx context.Context) error {
	if err := c.client.Open(ctx); err != nil {
		return err
	}
	return nil
}

func (c *clientTest) Close(ctx context.Context) error {
	if err := c.client.Close(ctx); err != nil {
		return err
	}
	return nil
}

func (c *clientTest) TestClient(t *testing.T) {
	// generate context
	ctx := t.Context()

	// create employee
	birthDate, hireDate := time.Now().Unix(), time.Now().Unix()
	firstName := internal.GenerateId()[:14]
	lastName := internal.GenerateId()[:16]
	gender := "M"
	employeeCreated, err := c.EmployeeCreate(ctx, data.EmployeePartial{
		BirthDate: &birthDate,
		FirstName: &firstName,
		LastName:  &lastName,
		HireDate:  &hireDate,
		Gender:    &gender,
	})
	assert.Nil(t, err)
	assert.NotNil(t, employeeCreated)
	empNo := employeeCreated.EmpNo
	defer func(empNo int64) {
		_ = c.EmployeeDelete(ctx, empNo)
	}(empNo)

	// read employee
	employeeRead, err := c.EmployeeRead(ctx, empNo)
	assert.Nil(t, err)
	assert.NotNil(t, employeeRead)
	assert.Equal(t, employeeCreated, employeeRead)

	// update employee
	updatedFirstName := internal.GenerateId()[:14]
	updatedLastName := internal.GenerateId()[:16]
	employeeUpdated, err := c.EmployeeUpdate(ctx, empNo, data.EmployeePartial{
		FirstName: &updatedFirstName,
		LastName:  &updatedLastName,
	})
	assert.Nil(t, err)
	assert.NotNil(t, employeeUpdated)

	// read employee
	employeeRead, err = c.EmployeeRead(ctx, empNo)
	assert.Nil(t, err)
	assert.NotNil(t, employeeRead)
	assert.Equal(t, employeeUpdated, employeeRead)

	// delete employee
	err = c.EmployeeDelete(ctx, empNo)
	assert.Nil(t, err)
}

func testClient(t *testing.T, cacheType string) {
	c := newClientTest(cacheType)

	ctx := t.Context()
	err := c.Configure(envs)
	if !assert.Nil(t, err) {
		assert.FailNow(t, "unable to configure testClient")
	}
	err = c.Open(ctx)
	if !assert.Nil(t, err) {
		assert.FailNow(t, "unable to open testClient")
	}
	defer func() {
		if err := c.Close(ctx); err != nil {
			t.Logf("error while closing testClient: %s", err)
		}
	}()
	t.Run("Client", c.TestClient)
}

func TestClientMemory(t *testing.T) {
	testClient(t, "memory")
}

func TestClientRedis(t *testing.T) {
	testClient(t, "redis")
}
