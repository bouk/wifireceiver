package wifireceiver

import (
	"context"
	"errors"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/scraper"
	"go.opentelemetry.io/collector/scraper/scraperhelper"
)

var (
	Type = component.MustNewType("wifi")
)

func NewFactory() receiver.Factory {
	return receiver.NewFactory(
		Type,
		createDefaultConfig,
		receiver.WithMetrics(createMetricsReceiver, component.StabilityLevelAlpha),
	)
}

func createDefaultConfig() component.Config {
	return &Config{}
}

func createMetricsReceiver(
	ctx context.Context,
	set receiver.Settings,
	cfg component.Config,
	next consumer.Metrics,
) (receiver.Metrics, error) {
	receiverConfig, ok := cfg.(*Config)
	if !ok {
		return nil, errors.New("receiverConfig is not a valid wifi config")
	}

	opts := []scraperhelper.ControllerOption{}

	wifiScraper, err := newScraper(set.Logger)
	if err != nil {
		return nil, err
	}

	scraper, err := scraper.NewMetrics(wifiScraper.Scrape)
	if err != nil {
		return nil, err
	}

	opts = append(opts, scraperhelper.AddScraper(Type, scraper))
	return scraperhelper.NewMetricsController(&receiverConfig.ControllerConfig, set, next, opts...)
}
