package telemetry_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/claudioed/offer-availability/internal/adapters/outbound/telemetry"
)

func TestConsumerLagGaugeReportsSecondsPerConsumer(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(previous) })

	lag := map[string]time.Duration{"node-topology": 90 * time.Second, "seller-inbound": 0}
	var sources []telemetry.ConsumerLagSource
	for _, name := range []string{"node-topology", "seller-inbound"} {
		sources = append(sources, telemetry.ConsumerLagSource{Name: name, Lag: func() time.Duration { return lag[name] }})
	}
	// A source without a name or a reader is ignored.
	sources = append(sources, telemetry.ConsumerLagSource{Name: "no-reader"}, telemetry.ConsumerLagSource{Lag: func() time.Duration { return time.Hour }})
	if err := telemetry.RegisterConsumerLag(sources...); err != nil {
		t.Fatalf("RegisterConsumerLag: %v", err)
	}

	got := lagPoints(t, reader)
	if len(got) != 2 || got["node-topology"] != 90 || got["seller-inbound"] != 0 {
		t.Fatalf("data points = %v, want node-topology=90 seller-inbound=0", got)
	}
	// An observable gauge reads the CURRENT lag at every collection.
	lag["node-topology"] = 0
	lag["seller-inbound"] = 1500 * time.Millisecond
	got = lagPoints(t, reader)
	if got["node-topology"] != 0 || got["seller-inbound"] != 1.5 {
		t.Fatalf("after recovery = %v", got)
	}
}

// lagPoints collects availability.consumer.lag_seconds keyed by the consumer attribute.
func lagPoints(t *testing.T, reader *sdkmetric.ManualReader) map[string]float64 {
	t.Helper()
	var collected metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &collected); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	got := map[string]float64{}
	for _, scope := range collected.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "availability.consumer.lag_seconds" {
				continue
			}
			if m.Unit != "s" || m.Description == "" {
				t.Errorf("unit = %q, description empty = %v", m.Unit, m.Description == "")
			}
			gauge, ok := m.Data.(metricdata.Gauge[float64])
			if !ok {
				t.Fatalf("data = %T, want a float64 Gauge", m.Data)
			}
			for _, dp := range gauge.DataPoints {
				name, _ := dp.Attributes.Value("consumer")
				got[name.AsString()] = dp.Value
			}
		}
	}
	return got
}
