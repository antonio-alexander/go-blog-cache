package scenarios

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	internal "github.com/antonio-alexander/go-blog-cache/internal"
	client "github.com/antonio-alexander/go-blog-cache/internal/client"
	data "github.com/antonio-alexander/go-blog-cache/internal/data"

	pkgcontext "github.com/antonio-alexander/go-blog-cache/internal/pkg/context"
	pkglogger "github.com/antonio-alexander/go-blog-cache/internal/pkg/logger"
)

func ScenarioStampedingHerd(ctx context.Context, envs map[string]string, logger pkglogger.Logger,
	clients ...client.Client) error {
	const minClients int = 2

	var wg sync.WaitGroup

	readInterval := time.Second
	if s := envs["SCENARIO_READ_INTERVAL"]; s != "" {
		i, _ := strconv.Atoi(s)
		readInterval = time.Duration(i) * time.Second
	}
	updateInterval := 2 * time.Second
	if s := envs["SCENARIO_UPDATE_INTERVAL"]; s != "" {
		i, _ := strconv.Atoi(s)
		updateInterval = time.Duration(i) * time.Second
	}
	scenarioDuration := 10 * time.Second
	if s := envs["SCENARIO_DURATION"]; s != "" {
		i, _ := strconv.Atoi(s)
		scenarioDuration = time.Duration(i) * time.Second
	}
	if len(clients) < minClients {
		return errors.New("not enough clients provided")
	}

	//generate context
	correlationId := internal.GenerateId()
	ctx = pkgcontext.WithCorrelationId(ctx, correlationId)
	logger.Info(ctx, "generated correlation id")

	// create employee using the first client
	birthDate := time.Now().Unix()
	firstName := internal.GenerateId()[:14]
	lastName := internal.GenerateId()[:16]
	gender, hireDate := "M", time.Now().Unix()
	employeeCreated, err := clients[0].EmployeeCreate(ctx, data.EmployeePartial{
		BirthDate: &birthDate,
		FirstName: &firstName,
		LastName:  &lastName,
		Gender:    &gender,
		HireDate:  &hireDate,
	})
	if err != nil {
		return err
	}
	empNo := employeeCreated.EmpNo
	defer func(empNo int64) {
		_ = clients[0].EmployeeDelete(ctx, empNo)
		logger.Info(ctx, "deleted employee: %d", empNo)
	}(empNo)
	logger.Info(ctx, "created employee: %d", empNo)

	//generate start/stop channels
	start, stop := make(chan struct{}), make(chan struct{})

	//create writer go routine
	wg.Add(1)
	go func(ctx context.Context, client client.Client) {
		defer wg.Done()
		firstName := internal.GenerateId()[:14]
		lastName := internal.GenerateId()[:16]
		updateEmployeeFx := func(ctx context.Context) error {
			if _, err := client.EmployeeUpdate(ctx, empNo,
				data.EmployeePartial{
					FirstName: &firstName,
					LastName:  &lastName,
				}); err != nil {
				return err
			}
			return nil
		}
		tUpdate := time.NewTicker(updateInterval)
		defer tUpdate.Stop()
		<-start
		for {
			select {
			case <-stop:
				return
			case <-tUpdate.C:
				if err := updateEmployeeFx(ctx); err != nil {
					logger.Error(ctx, "error while updating employee: %s", err)
				}
			}
		}
	}(ctx, clients[0])

	//create reader go routines
	for i := 1; i < len(clients); i++ {
		wg.Add(1)
		go func(ctx context.Context, clientNumber int, client client.Client) {
			defer wg.Done()
			readEmployeeFx := func(ctx context.Context) error {
				if _, err := client.EmployeeRead(ctx, empNo); err != nil {
					return err
				}
				return nil
			}
			tRead := time.NewTicker(readInterval)
			defer tRead.Stop()
			<-start
			for {
				select {
				case <-stop:
					return
				case <-tRead.C:
					if err := readEmployeeFx(ctx); err != nil {
						logger.Error(ctx, "error while reading employee: %s", err)
					} else {
						logger.Info(ctx, "successfully read employee (%d)", empNo)
					}
				}
			}
		}(ctx, i, clients[i])
	}

	//clear cache and start the go routines
	if err := clients[0].CacheClear(ctx); err != nil {
		return err
	}
	close(start)

	//allow go routines to run
	<-time.After(scenarioDuration)

	//stop go routines
	close(stop)
	wg.Wait()
	return nil
}

func ScenarioSleepSaturation(ctx context.Context, envs map[string]string, logger pkglogger.Logger, clients ...client.Client) error {
	const minClients int = 1

	var wg sync.WaitGroup

	readInterval := time.Second
	if s := envs["SCENARIO_READ_INTERVAL"]; s != "" {
		i, _ := strconv.Atoi(s)
		readInterval = time.Duration(i) * time.Second
	}
	scenarioDuration := 10 * time.Second
	if s := envs["SCENARIO_DURATION"]; s != "" {
		i, _ := strconv.Atoi(s)
		scenarioDuration = time.Duration(i) * time.Second
	}
	scenarioSleepDuration := int64(1)
	if s := envs["SCENARIO_SLEEP_DURATION"]; s != "" {
		scenarioSleepDuration, _ = strconv.ParseInt(s, 10, 64)
	}
	scenarioSleepId := ""
	if s := envs["SCENARIO_SLEEP_ID"]; s != "" {
		scenarioSleepId = s
	}
	if len(clients) < minClients {
		return errors.New("not enough clients provided")
	}

	//generate context
	correlationId := internal.GenerateId()
	ctx = pkgcontext.WithCorrelationId(ctx, correlationId)
	logger.Info(ctx, "generated correlation id")

	//generate start/stop channels
	start, stop := make(chan struct{}), make(chan struct{})

	//create go routines to sleep concurrently
	for i := range clients {
		wg.Add(1)
		go func(ctx context.Context, clientNumber int, client client.Client) {
			defer wg.Done()
			sleepFx := func(ctx context.Context) error {
				if _, err := client.Sleep(ctx, data.Sleep{
					Id:       scenarioSleepId,
					Duration: scenarioSleepDuration,
				}); err != nil {
					return err
				}
				return nil
			}
			tRead := time.NewTicker(readInterval)
			defer tRead.Stop()
			<-start
			for {
				select {
				case <-stop:
					return
				case <-tRead.C:
					if err := sleepFx(ctx); err != nil {
						logger.Error(ctx, "error while sleeping",
							slog.String("error", err.Error()))
					}
				}
			}
		}(ctx, i, clients[i])
	}

	//start the scenarios
	close(start)

	//allow go routines to run
	<-time.After(scenarioDuration)

	//stop go routines
	close(stop)
	wg.Wait()
	return nil
}
