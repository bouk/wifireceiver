package wifireceiver

import (
	"context"

	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

type wifiScraper struct {
	logger *zap.Logger
}

func newScraper(logger *zap.Logger) (*wifiScraper, error) {
	return &wifiScraper{logger: logger}, nil
}

func (s *wifiScraper) Scrape(ctx context.Context) (pmetric.Metrics, error) {
	return pmetric.NewMetrics(), nil
}
