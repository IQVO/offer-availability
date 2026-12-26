package mcp_test

import (
	"context"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestToolCallsAreTraced(t *testing.T) {
	h := newHarness(t)
	tp := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(tp) })
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))

	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"browse_catalog", nil},
		{"get_catalog_item", map[string]any{"catalogItemId": "missing"}},
		{"jane.doe@example.com", nil},
	} {
		_, _ = h.session.CallTool(context.Background(), &sdk.CallToolParams{Name: c.tool, Arguments: c.args})
	}

	spans := recorder.Ended()
	want := []struct {
		name string
		code codes.Code
	}{{"mcp.tool browse_catalog", codes.Unset}, {"mcp.tool get_catalog_item", codes.Error}, {"mcp.tool unknown", codes.Error}}
	if len(spans) != len(want) {
		t.Fatalf("spans = %d, want %d", len(spans), len(want))
	}
	for i, w := range want {
		if spans[i].Name() != w.name || spans[i].Status().Code != w.code {
			t.Errorf("span %d = %q %v, want %q %v", i, spans[i].Name(), spans[i].Status().Code, w.name, w.code)
		}
	}
}
