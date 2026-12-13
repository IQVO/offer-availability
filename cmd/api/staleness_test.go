package main

import (
	"strings"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"

	inboundhttp "github.com/claudioed/offer-availability/internal/adapters/inbound/http"
	inboundkafka "github.com/claudioed/offer-availability/internal/adapters/inbound/kafka"
)

func TestConsumerSignalsAreNamedAfterTheConsumerAndFollowTheirProgress(t *testing.T) {
	behind := inboundkafka.NewProgress("node-topology")
	idle := inboundkafka.NewProgress("seller-inbound")
	behind.OnFetch(kafkago.Message{Time: time.Now().Add(-time.Hour)}) // an hour-old message in flight

	signals := consumerSignals(2*time.Minute, behind, idle)
	if len(signals) != 2 || signals[0].Name != "node-topology-consumer" || signals[1].Name != "seller-inbound-consumer" {
		t.Fatalf("signals = %+v", signals)
	}
	if stale, detail := signals[0].Check(); !stale || !strings.Contains(detail, "behind") {
		t.Fatalf("an hour-old message in flight: stale=%v detail=%q", stale, detail)
	}
	if stale, _ := signals[1].Check(); stale {
		t.Fatal("a consumer that never fetched anything is idle, not stale")
	}
	// The threshold is the configured one.
	if stale, _ := consumerSignals(2*time.Hour, behind)[0].Check(); stale {
		t.Fatal("behind by an hour is fine under a 2h threshold")
	}
}

// wireConsumerStaleness puts the signals on the gate, which still answers 200.
func TestWireConsumerStalenessKeepsReadyzAt200WhileDegraded(t *testing.T) {
	p := inboundkafka.NewProgress("customer-returns")
	p.OnFetch(kafkago.Message{Time: time.Now().Add(-time.Hour)})
	readiness := inboundhttp.NewReadiness(0, 0)
	if err := wireConsumerStaleness(readiness, 2*time.Minute, p); err != nil {
		t.Fatal(err)
	}
	if got := readiness.Degraded(); len(got) != 1 || got[0] != "customer-returns-consumer" {
		t.Fatalf("Degraded = %v", got)
	}
	// Degraded is not a verdict: the drain gate still says ready.
	if !readiness.Ready() {
		t.Fatal("a lagging consumer must not flip readiness")
	}
}
