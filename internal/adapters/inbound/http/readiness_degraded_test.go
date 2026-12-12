package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// signalFlag is a Signal whose verdict the test flips.
type signalFlag struct {
	stale  atomic.Bool
	detail atomic.Value
}

func newSignalFlag(name string) (*signalFlag, Signal) {
	f := &signalFlag{}
	f.detail.Store("behind by 3m")
	return f, Signal{Name: name, Check: func() (bool, string) { return f.stale.Load(), f.detail.Load().(string) }}
}

func serveReadyz(g *Readiness) (int, map[string]any) {
	rec := httptest.NewRecorder()
	readyz(g)(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func recordWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestReadyzReportsDegradedSignalsButStaysReady(t *testing.T) {
	node, nodeSig := newSignalFlag("node-topology-consumer")
	seller, sellerSig := newSignalFlag("seller-inbound-consumer")
	g := NewReadiness(0, 0).WithSignals(nodeSig, sellerSig)

	code, body := serveReadyz(g)
	if _, has := body["degraded"]; code != http.StatusOK || body["status"] != "ready" || has {
		t.Fatalf("healthy: %d %v (no degraded key when nothing is degraded)", code, body)
	}
	node.stale.Store(true)
	code, body = serveReadyz(g)
	if code != http.StatusOK || body["status"] != "ready" {
		t.Fatalf("a lagging consumer must not take the pod out of rotation: %d %v", code, body)
	}
	if got := body["degraded"]; len(got.([]any)) != 1 || got.([]any)[0] != "node-topology-consumer" {
		t.Fatalf("degraded = %v", got)
	}
	seller.stale.Store(true)
	if got := g.Degraded(); len(got) != 2 || got[0] != "node-topology-consumer" || got[1] != "seller-inbound-consumer" {
		t.Fatalf("Degraded = %v, in registration order", got)
	}
	// Recovery clears it.
	node.stale.Store(false)
	seller.stale.Store(false)
	if code, body = serveReadyz(g); code != http.StatusOK || body["degraded"] != nil {
		t.Fatalf("recovered: %d %v", code, body)
	}
}

func TestDegradedNeverOutranksTheDrainOrDependencyGate(t *testing.T) {
	f, sig := newSignalFlag("returns")
	f.stale.Store(true)
	g := NewReadiness(0, 0, Dependency{Name: "kafka", Check: func(context.Context) error { return errors.New("down") }}).WithSignals(sig)
	rec := httptest.NewRecorder()
	readyz(g)(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "dependency-unavailable") || strings.Contains(rec.Body.String(), "degraded") {
		t.Fatalf("a failing dependency is a 503 problem: %d %s", rec.Code, rec.Body)
	}
	g.SetNotReady()
	rec = httptest.NewRecorder()
	readyz(g)(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "not_ready") {
		t.Fatalf("draining: %d %s", rec.Code, rec.Body)
	}
}

func TestDegradedLogsOnTransitionsOnly(t *testing.T) {
	logs := recordWarnings(t)
	f, sig := newSignalFlag("node-topology-consumer")
	g := NewReadiness(0, 0).WithSignals(sig)
	for range 3 {
		g.Degraded()
	}
	f.stale.Store(true)
	for range 5 { // probes keep coming: still one line
		g.Degraded()
	}
	if got := strings.Count(logs.String(), "level=WARN"); got != 1 || !strings.Contains(logs.String(), "behind by 3m") || !strings.Contains(logs.String(), "node-topology-consumer") {
		t.Fatalf("want ONE warning naming the signal and why, got %d: %s", got, logs)
	}
	f.stale.Store(false)
	g.Degraded()
	g.Degraded()
	if strings.Count(logs.String(), "level=WARN") != 1 || strings.Count(logs.String(), "level=INFO") != 1 || !strings.Contains(logs.String(), "recovered") {
		t.Fatalf("recovery logs once at INFO: %s", logs)
	}
	f.stale.Store(true) // a second episode warns again
	g.Degraded()
	if got := strings.Count(logs.String(), "level=WARN"); got != 2 {
		t.Fatalf("second episode: %d warnings", got)
	}
}

func TestDegradedIsNilSafeAndIgnoresIncompleteSignals(t *testing.T) {
	var zero *Readiness
	if zero.Degraded() != nil || zero.WithSignals(Signal{Name: "x"}) != nil {
		t.Fatal("the nil gate has no signals")
	}
	g := NewReadiness(0, 0).WithSignals(Signal{Name: "no-check"}, Signal{Check: func() (bool, string) { return true, "" }})
	if g.Degraded() != nil {
		t.Fatalf("a signal without a name or a check is dropped: %v", g.Degraded())
	}
}
