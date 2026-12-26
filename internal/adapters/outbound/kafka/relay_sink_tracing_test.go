package kafka

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/offer-availability/internal/application/outbox"
)

func TestSendStartsAProducerSpanPerMessage(t *testing.T) {
	tp, prop := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTracerProvider(tp); otel.SetTextMapPropagator(prop) })
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})

	w := &recordingWriter{err: errors.New("broker down")}
	stored := outbox.Header{Key: "traceparent", Value: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"}
	_ = NewRelaySinkWithWriter(w).Send(context.Background(),
		outbox.Message{Topic: "a", Headers: []outbox.Header{stored}}, outbox.Message{Topic: "b"})

	spans := recorder.Ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	first := spans[0]
	if first.Name() != "a publish" || first.SpanKind() != trace.SpanKindProducer || first.Status().Code != codes.Error {
		t.Errorf("span = %q %v %v", first.Name(), first.SpanKind(), first.Status())
	}
	if first.Parent().SpanID().String() != "00f067aa0ba902b7" {
		t.Errorf("parent = %s, want the stored context", first.Parent().SpanID())
	}
	headers := w.batches[0][0].Headers
	if len(headers) != 1 || !strings.Contains(string(headers[0].Value), first.SpanContext().SpanID().String()) {
		t.Errorf("headers = %v, want one traceparent naming the producer span", headers)
	}
}
