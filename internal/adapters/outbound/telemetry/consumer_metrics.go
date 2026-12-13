package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// consumerLagName is how far behind each Kafka consumer is (ADR 0017): the age
// of the message it is working on, or how long that message has been stuck, 0
// for a consumer that is waiting on a quiet topic. Follows the fleet naming
// <ctx>.<noun>.<unit>.
const consumerLagName = "availability.consumer.lag_seconds"

const consumerKey = attribute.Key("consumer")

// ConsumerLagSource is one consumer's lag reader. The composition root builds
// it from the inbound adapter's Progress, so this package imports nothing from
// the inbound side.
type ConsumerLagSource struct {
	// Name is the value of the `consumer` attribute (node-topology,
	// seller-inbound, customer-returns).
	Name string
	// Lag returns the current lag.
	Lag func() time.Duration
}

// RegisterConsumerLag registers the observable gauge availability.consumer.lag_seconds
// against the global MeterProvider (a no-op until Setup installs a real one);
// every collection reads each source's current lag. A source without a name or
// a Lag is ignored. Call it after Setup so the instrument binds to the real
// MeterProvider.
func RegisterConsumerLag(sources ...ConsumerLagSource) error {
	_, err := otel.Meter(meterName).Float64ObservableGauge(
		consumerLagName,
		metric.WithDescription("How far behind each Kafka consumer is, in seconds, by consumer: the broker-timestamp age of the message "+
			"it is working on or how long that message has been stuck (handler, dead-letter publish, offset commit retry, fetch failures). "+
			"0 while the consumer waits on a quiet topic. A value past CONSUMER_STALE_AFTER also shows as `degraded` on /readyz."),
		metric.WithUnit("s"),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			for _, s := range sources {
				if s.Name == "" || s.Lag == nil {
					continue
				}
				o.Observe(s.Lag().Seconds(), metric.WithAttributes(consumerKey.String(s.Name)))
			}
			return nil
		}),
	)
	return err
}
