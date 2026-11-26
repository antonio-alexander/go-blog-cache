package service

import (
	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
)

const (
	counterNameInFlightRequests   string = "http_server_requests_in_flight"
	counterNameRequestsTotal      string = "http_server_requests_total"
	counterNameRequestsSuccessful string = "http_server_requests_success"
	counterNameRequestsFailed     string = "http_server_requests_failure"
	counterNamePanicsTotal        string = "http_server_panics_total"
)

func createCounters(meter pkgmetrics.Meter, counterHelper *pkgmetrics.Int64CounterHelper) error {
	for _, counterName := range []string{
		counterNamePanicsTotal,
		counterNameRequestsTotal,
		counterNameRequestsSuccessful,
		counterNameRequestsFailed,
	} {
		switch counterName {
		default:
			return pkgerrors.Must(pkgerrors.New("unsupported counter name"))
		case counterNamePanicsTotal:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the number of panics"); err != nil {
				return err
			}
		case counterNameRequestsTotal:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the total number of requests handled"); err != nil {
				return err
			}
		case counterNameRequestsSuccessful:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the total number of successful requests"); err != nil {
				return err
			}
		case counterNameRequestsFailed:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the total number of failed requests"); err != nil {
				return err
			}
		}
	}
	return nil
}

func createUpDownCounters(meter pkgmetrics.Meter, counterHelper *pkgmetrics.Int64UpDownCounterHelper) error {
	for _, counterName := range []string{
		counterNameInFlightRequests,
	} {
		switch counterName {
		default:
			return pkgerrors.Must(pkgerrors.New("unsupported counter name"))
		case counterNameInFlightRequests:
			if err := counterHelper.CreateCounter(meter, counterName,
				"counts the total number of active requests"); err != nil {
				return err
			}
		}
	}
	return nil
}
