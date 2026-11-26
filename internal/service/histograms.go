package service

import (
	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
	pkgmetrics "github.com/antonio-alexander/go-blog-cache/internal/pkg/metrics"
)

const histogramNameDuration string = "http_server_request_duration"

func createHistograms(meter pkgmetrics.Meter, float64Helper *pkgmetrics.Float64HistogramHelper) error {
	for _, histogramName := range []string{
		histogramNameDuration,
	} {
		switch histogramName {
		default:
			return pkgerrors.Must(pkgerrors.New("unsupported histogram name"))
		case histogramNameDuration:
			if err := float64Helper.CreateHistogram(meter, histogramName,
				"determines the aggregate latency of each request"); err != nil {
				return err
			}
		}
	}
	return nil
}
