package a2a

import (
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestSkillSpanNeverCarriesClientText(t *testing.T) {
	tp := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(tp) })
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))

	newWire(t, Deps{}).skill(t, "jane.doe@example.com", nil)

	spans := recorder.Ended()
	var found bool
	for _, s := range spans {
		if s.Name() == "a2a.skill unknown" {
			found = true
			if s.Status().Code != codes.Error || s.Status().Description == "" {
				t.Errorf("status = %v, want Error with the problem title", s.Status())
			}
			if got := s.Status().Description; got != problemUnknownSkill("x").Title {
				t.Errorf("description = %q, want the title only", got)
			}
		}
	}
	if !found {
		t.Fatalf("no \"a2a.skill unknown\" span in %d spans", len(spans))
	}
}
