// Copyright 2025 Bouke van der Bijl
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package wifireceiver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/mdlayher/wifi"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

var _ wifiStater = &wifi.Client{}

// wifiStater is an interface used to swap out a *wifi.Client for testing.
type wifiStater interface {
	BSS(ifi *wifi.Interface) (*wifi.BSS, error)
	Close() error
	Interfaces() ([]*wifi.Interface, error)
	StationInfo(ifi *wifi.Interface) ([]*wifi.StationInfo, error)
	SurveyInfo(ifi *wifi.Interface) ([]*wifi.SurveyInfo, error)
}

type wifiScraper struct {
	logger *zap.Logger
	client wifiStater
}

func newScraper(logger *zap.Logger) (*wifiScraper, error) {
	client, err := wifi.New()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("wifi metrics not available: %w", err)
		}

		if errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("permission denied: %w", err)
		}

		return nil, fmt.Errorf("failed to access wifi data: %w", err)
	}

	return &wifiScraper{
		logger: logger,
		client: client,
	}, nil
}

func (s *wifiScraper) Scrape(ctx context.Context) (pmetric.Metrics, error) {
	metrics := pmetric.NewMetrics()

	if err := s.collectMetrics(s.client, metrics); err != nil {
		return metrics, err
	}

	return metrics, nil
}

func (s *wifiScraper) collectMetrics(stat wifiStater, metrics pmetric.Metrics) error {
	ifis, err := stat.Interfaces()
	if err != nil {
		return fmt.Errorf("failed to retrieve wifi interfaces: %w", err)
	}

	rm := metrics.ResourceMetrics().AppendEmpty()
	scopeMetrics := rm.ScopeMetrics().AppendEmpty()
	now := pcommon.NewTimestampFromTime(time.Now())

	for _, ifi := range ifis {
		// Some virtual devices have no "name" and should be skipped.
		if ifi.Name == "" {
			continue
		}

		s.logger.Debug("probing wifi device", zap.String("device", ifi.Name), zap.String("type", ifi.Type.String()))

		// Interface frequency
		s.addGauge(scopeMetrics, "wifi.interface.frequency",
			"The current frequency a WiFi interface is operating at, in megahertz.",
			"MHz",
			float64(ifi.Frequency),
			map[string]string{"device": ifi.Name},
			now)

		// BSS information
		bss, err := stat.BSS(ifi)
		switch {
		case err == nil:
			s.collectBSSMetrics(scopeMetrics, ifi.Name, bss, now)
		case errors.Is(err, os.ErrNotExist):
			s.logger.Debug("BSS information not found for wifi device", zap.String("device", ifi.Name))
		default:
			return fmt.Errorf("failed to retrieve BSS for device %s: %w", ifi.Name, err)
		}

		// Station information
		stations, err := stat.StationInfo(ifi)
		switch {
		case err == nil:
			for _, station := range stations {
				s.collectStationMetrics(scopeMetrics, ifi.Name, station, now)
			}
		case errors.Is(err, os.ErrNotExist):
			s.logger.Debug("station information not found for wifi device", zap.String("device", ifi.Name))
		default:
			return fmt.Errorf("failed to retrieve station info for device %s: %w", ifi.Name, err)
		}

		// Survey information
		surveys, err := stat.SurveyInfo(ifi)
		switch {
		case err == nil:
			for _, survey := range surveys {
				s.collectSurveyMetrics(scopeMetrics, ifi.Name, survey, now)
			}
		case errors.Is(err, os.ErrNotExist):
			s.logger.Debug("survey information not found for wifi device", zap.String("device", ifi.Name))
		default:
			return fmt.Errorf("failed to retrieve survey info for device %s: %w", ifi.Name, err)
		}
	}

	return nil
}

func (s *wifiScraper) collectBSSMetrics(scopeMetrics pmetric.ScopeMetrics, device string, bss *wifi.BSS, now pcommon.Timestamp) {
	// Synthetic metric which provides wifi station info
	attrs := map[string]string{
		"device": device,
		"bssid":  bss.BSSID.String(),
		"ssid":   bss.SSID,
		"mode":   bssStatusMode(bss.Status),
	}
	s.addGauge(scopeMetrics, "wifi.station.info",
		"Labeled WiFi interface station information as provided by the operating system.",
		"1",
		1,
		attrs,
		now)
}

func (s *wifiScraper) collectStationMetrics(scopeMetrics pmetric.ScopeMetrics, device string, info *wifi.StationInfo, now pcommon.Timestamp) {
	labels := map[string]string{
		"device":      device,
		"mac_address": info.HardwareAddr.String(),
	}

	// Counters
	s.addSum(scopeMetrics, "wifi.station.connected.total",
		"The total number of seconds a station has been connected to an access point.",
		"s",
		info.Connected.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.station.receive.bytes",
		"The total number of bytes received by a WiFi station.",
		"By",
		float64(info.ReceivedBytes),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.station.transmit.bytes",
		"The total number of bytes transmitted by a WiFi station.",
		"By",
		float64(info.TransmittedBytes),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.station.transmit.retries",
		"The total number of times a station has had to retry while sending a packet.",
		"1",
		float64(info.TransmitRetries),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.station.transmit.failed",
		"The total number of times a station has failed to send a packet.",
		"1",
		float64(info.TransmitFailed),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.station.beacon.loss",
		"The total number of times a station has detected a beacon loss.",
		"1",
		float64(info.BeaconLoss),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.station.transmitted.packets",
		"The total number of packets transmitted by a station.",
		"1",
		float64(info.TransmittedPackets),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.station.received.packets",
		"The total number of packets received by a station.",
		"1",
		float64(info.ReceivedPackets),
		labels,
		now,
		true)

	// Gauges
	s.addGauge(scopeMetrics, "wifi.station.inactive",
		"The number of seconds since any wireless activity has occurred on a station.",
		"s",
		info.Inactive.Seconds(),
		labels,
		now)

	s.addGauge(scopeMetrics, "wifi.station.receive.bitrate",
		"The current WiFi receive bitrate of a station, in bits per second.",
		"bps",
		float64(info.ReceiveBitrate),
		labels,
		now)

	s.addGauge(scopeMetrics, "wifi.station.transmit.bitrate",
		"The current WiFi transmit bitrate of a station, in bits per second.",
		"bps",
		float64(info.TransmitBitrate),
		labels,
		now)

	s.addGauge(scopeMetrics, "wifi.station.signal",
		"The current WiFi signal strength, in decibel-milliwatts (dBm).",
		"dBm",
		float64(info.Signal),
		labels,
		now)
}

func (s *wifiScraper) collectSurveyMetrics(scopeMetrics pmetric.ScopeMetrics, device string, info *wifi.SurveyInfo, now pcommon.Timestamp) {
	labels := map[string]string{
		"device":        device,
		"frequency_mhz": fmt.Sprint(info.Frequency),
	}

	// Gauge
	s.addGauge(scopeMetrics, "wifi.survey.noise",
		"The noise level in decibel-milliwatts (dBm).",
		"dBm",
		float64(info.Noise),
		labels,
		now)

	// Counters
	s.addSum(scopeMetrics, "wifi.survey.channel.time",
		"The time the radio spent on the channel in seconds.",
		"s",
		info.ChannelTime.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.survey.channel.time.active",
		"The time the radio spent on the channel while it was active in seconds.",
		"s",
		info.ChannelTimeActive.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.survey.channel.time.busy",
		"The time the radio spent on the channel while it was busy in seconds.",
		"s",
		info.ChannelTimeBusy.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.survey.channel.time.ext_busy",
		"The time the radio spent on the channel while it was busy with external traffic in seconds.",
		"s",
		info.ChannelTimeExtBusy.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.survey.channel.time.bss_rx",
		"The time the radio spent on the channel receiving data from a BSS in seconds.",
		"s",
		info.ChannelTimeBssRx.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.survey.channel.time.rx",
		"The time the radio spent on the channel receiving data in seconds.",
		"s",
		info.ChannelTimeRx.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.survey.channel.time.tx",
		"The time the radio spent on the channel transmitting data in seconds.",
		"s",
		info.ChannelTimeTx.Seconds(),
		labels,
		now,
		true)

	s.addSum(scopeMetrics, "wifi.survey.channel.time.scan",
		"The time the radio spent on the channel while it was scanning in seconds.",
		"s",
		info.ChannelTimeScan.Seconds(),
		labels,
		now,
		true)

	// Gauge for InUse
	var inUseValue float64
	if info.InUse {
		inUseValue = 1
	}
	s.addGauge(scopeMetrics, "wifi.survey.in_use",
		"Indicates if the channel is currently in use (1 for in use, 0 for not in use).",
		"1",
		inUseValue,
		labels,
		now)
}

func (s *wifiScraper) addGauge(scopeMetrics pmetric.ScopeMetrics, name, description, unit string, value float64, attributes map[string]string, timestamp pcommon.Timestamp) {
	metric := scopeMetrics.Metrics().AppendEmpty()
	metric.SetName(name)
	metric.SetDescription(description)
	metric.SetUnit(unit)

	gauge := metric.SetEmptyGauge()
	dp := gauge.DataPoints().AppendEmpty()
	dp.SetTimestamp(timestamp)
	dp.SetDoubleValue(value)

	attrs := dp.Attributes()
	for k, v := range attributes {
		attrs.PutStr(k, v)
	}
}

func (s *wifiScraper) addSum(scopeMetrics pmetric.ScopeMetrics, name, description, unit string, value float64, attributes map[string]string, timestamp pcommon.Timestamp, monotonic bool) {
	metric := scopeMetrics.Metrics().AppendEmpty()
	metric.SetName(name)
	metric.SetDescription(description)
	metric.SetUnit(unit)

	sum := metric.SetEmptySum()
	sum.SetIsMonotonic(monotonic)
	sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)

	dp := sum.DataPoints().AppendEmpty()
	dp.SetTimestamp(timestamp)
	dp.SetDoubleValue(value)

	attrs := dp.Attributes()
	for k, v := range attributes {
		attrs.PutStr(k, v)
	}
}

func bssStatusMode(status wifi.BSSStatus) string {
	switch status {
	case wifi.BSSStatusAuthenticated, wifi.BSSStatusAssociated:
		return "client"
	case wifi.BSSStatusIBSSJoined:
		return "ad-hoc"
	default:
		return "unknown"
	}
}
