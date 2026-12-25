// Package producespan starts the producer span of one published Kafka message
// (relay and dead-letter publishes).
package producespan

import (
	"context"
	"slices"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "offer-availability/kafka/producer"

// Start begins "<topic> publish". The parent is the trace stored in msg's
// headers (what the outbox row carries), else the span in ctx. The span context
// then replaces the headers' traceparent, so consumers parent on this span.
// end records the write error and closes the span.
func Start(ctx context.Context, msg *kafkago.Message) (context.Context, func(error)) {
	propagator := otel.GetTextMapPropagator()
	msg.Headers = slices.Clone(msg.Headers)
	carrier := headerCarrier{&msg.Headers}
	ctx = propagator.Extract(ctx, carrier)
	ctx, span := otel.Tracer(tracerName).Start(ctx, msg.Topic+" publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(msg.Topic),
			semconv.MessagingOperationName("publish"),
		),
	)
	propagator.Inject(ctx, carrier)
	return ctx, func(err error) {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "publish failed")
		}
		span.End()
	}
}

// headerCarrier adapts kafka-go headers to propagation.TextMapCarrier.
type headerCarrier struct{ headers *[]kafkago.Header }

func (c headerCarrier) Get(key string) string {
	for _, h := range *c.headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func (c headerCarrier) Set(key, value string) {
	for i := range *c.headers {
		if (*c.headers)[i].Key == key {
			(*c.headers)[i].Value = []byte(value)
			return
		}
	}
	*c.headers = append(*c.headers, kafkago.Header{Key: key, Value: []byte(value)})
}

func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(*c.headers))
	for _, h := range *c.headers {
		keys = append(keys, h.Key)
	}
	return keys
}
