package kafka

import (
	"context"
	"errors"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/offer-availability/internal/application/errdesc"
)

// consumerTracerName is the instrumentation scope of the consumer spans.
const consumerTracerName = "offer-availability/inbound/kafka"

// headerCarrier adapts a kafka-go header slice to propagation.TextMapCarrier
// for READING the W3C traceparent/tracestate the producer's outbox relay
// published, so the consumer span becomes a child of the span that enqueued the
// event. kafka-go has no OTel instrumentation of its own. It is read-only: Set
// is a no-op because a consumer never re-injects into the message it read.
type headerCarrier struct {
	headers []kafkago.Header
}

var _ propagation.TextMapCarrier = headerCarrier{}

// Get returns the value of the first header with the given key, or "".
func (c headerCarrier) Get(key string) string {
	for _, h := range c.headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

// Set is a no-op: see the type comment.
func (c headerCarrier) Set(string, string) {}

// Keys lists every header key present.
func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(c.headers))
	for _, h := range c.headers {
		keys = append(keys, h.Key)
	}
	return keys
}

// handleTraced runs one handling attempt of msg inside a consumer span named
// "<topic> process", parented to the trace carried in the message headers (a
// message without them starts a new trace). The ctx the handlers receive
// carries that span, so the use case's logs get its trace_id and any event the
// handler enqueues continues the same trace. A returned error marks the span.
func (c *NodeConsumer) handleTraced(ctx context.Context, msg kafkago.Message) error {
	return traceHandling(ctx, msg, NodeTopic, c.HandleMessage)
}

// traceHandling is handleTraced for any consumer: defaultTopic names the span
// of a message that carries no topic, handle is the consumer's HandleMessage.
func traceHandling(ctx context.Context, msg kafkago.Message, defaultTopic string, handle func(context.Context, []byte) error) error {
	topic := msg.Topic
	if topic == "" {
		topic = defaultTopic
	}
	ctx = otel.GetTextMapPropagator().Extract(ctx, headerCarrier{headers: msg.Headers})
	ctx, span := otel.Tracer(consumerTracerName).Start(ctx, topic+" process",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName("process"),
		),
	)
	defer span.End()

	err := handle(ctx, msg.Value)
	if err != nil {
		desc := errdesc.Safe(err)
		span.RecordError(errors.New(desc))
		span.SetStatus(codes.Error, desc)
		return &spanError{err: err, span: span.SpanContext()}
	}
	return nil
}

// spanError carries the consumer span of a failed attempt out to the run loop,
// so its log lines and the dead-letter publish stay on the same trace.
type spanError struct {
	err  error
	span trace.SpanContext
}

func (e *spanError) Error() string { return e.err.Error() }
func (e *spanError) Unwrap() error { return e.err }

// withSpanOf returns ctx carrying the consumer span context err came from.
func withSpanOf(ctx context.Context, err error) context.Context {
	var se *spanError
	if errors.As(err, &se) {
		return trace.ContextWithSpanContext(ctx, se.span)
	}
	return ctx
}
