package main

import (
	"time"

	inboundhttp "github.com/claudioed/offer-availability/internal/adapters/inbound/http"
	inboundkafka "github.com/claudioed/offer-availability/internal/adapters/inbound/kafka"
	"github.com/claudioed/offer-availability/internal/adapters/outbound/telemetry"
)

// consumerSignals turns each consumer's Progress into a degraded signal of
// /readyz: stale once the consumer has been behind or stuck for longer than
// after (CONSUMER_STALE_AFTER). It is a signal, never a dependency: /readyz
// stays 200 (ADR 0017).
func consumerSignals(after time.Duration, progresses ...*inboundkafka.Progress) []inboundhttp.Signal {
	signals := make([]inboundhttp.Signal, 0, len(progresses))
	for _, p := range progresses {
		signals = append(signals, inboundhttp.Signal{
			Name:  p.Name() + "-consumer",
			Check: func() (bool, string) { return p.Stale(after) },
		})
	}
	return signals
}

// wireConsumerStaleness is the composition-root seam between the inbound Kafka
// adapter (Progress), the inbound HTTP adapter (readiness) and the telemetry
// adapter (the lag gauge): it registers the degraded signals on readiness and
// the gauge availability.consumer.lag_seconds{consumer}. Call it before the
// listener binds.
func wireConsumerStaleness(readiness *inboundhttp.Readiness, after time.Duration, progresses ...*inboundkafka.Progress) error {
	readiness.WithSignals(consumerSignals(after, progresses...)...)
	sources := make([]telemetry.ConsumerLagSource, 0, len(progresses))
	for _, p := range progresses {
		sources = append(sources, telemetry.ConsumerLagSource{Name: p.Name(), Lag: p.Lag})
	}
	return telemetry.RegisterConsumerLag(sources...)
}
