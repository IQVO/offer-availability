//go:build integration

package postgres_test

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/claudioed/offer-availability/internal/adapters/outbound/postgres"
	"github.com/claudioed/offer-availability/internal/testing/pgtest"
)

func TestPoolTracesQueriesWithoutArgumentValues(t *testing.T) {
	tp := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(tp) })
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)

	pool, err := postgres.NewPool(context.Background(), pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, parent := provider.Tracer("test").Start(context.Background(), "request")
	var got string
	if err := pool.QueryRow(ctx, "SELECT $1::text", "secret-value").Scan(&got); err != nil {
		t.Fatal(err)
	}
	parent.End()

	var queried bool
	for _, s := range recorder.Ended() {
		queried = queried || strings.Contains(s.Name(), "SELECT")
		for _, a := range s.Attributes() {
			if strings.Contains(a.Value.Emit(), "secret-value") {
				t.Errorf("span %q carries the argument value in %s", s.Name(), a.Key)
			}
		}
	}
	if !queried {
		t.Fatalf("no query span in %d spans", len(recorder.Ended()))
	}
}
