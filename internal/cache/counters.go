package cache

import (
	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
)

const (
	CounterNameEmployeeHit   string = "employee_hit"
	CounterNameEmployeeMiss  string = "employee_miss"
	CounterNameEmployeesHit  string = "employees_hit"
	CounterNameEmployeesMiss string = "employees_miss"
	CounterNameSleepHit      string = "sleep_hit"
	CounterNameSleepMiss     string = "sleep_miss"
)

func createCounters(meter pkgmetrics.Meter, counterHelper *pkgmetrics.Int64CounterHelper) error {
	for _, counterName := range []string{
		CounterNameEmployeeHit,
		CounterNameEmployeeMiss,
		CounterNameEmployeesHit,
		CounterNameEmployeesMiss,
		CounterNameSleepHit,
		CounterNameSleepMiss,
	} {
		switch counterName {
		default:
			return pkgerrors.Must(pkgerrors.New("unsupported counter name"))
		case CounterNameEmployeeHit:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the number of employee hits"); err != nil {
				return err
			}
		case CounterNameEmployeeMiss:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the number of employee miss"); err != nil {
				return err
			}
		case CounterNameEmployeesHit:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the number of employees hits"); err != nil {
				return err
			}
		case CounterNameEmployeesMiss:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the number of employees miss"); err != nil {
				return err
			}
		case CounterNameSleepHit:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the number of sleep hits"); err != nil {
				return err
			}
		case CounterNameSleepMiss:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the number of sleep miss"); err != nil {
				return err
			}
		}
	}
	return nil
}
