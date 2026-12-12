//go:build integration

package main

// ADR 0017 against a real broker: a consumer whose handler never returns keeps
// the service READY (/readyz 200) but DEGRADED, and recovers once it moves on.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	inboundhttp "github.com/claudioed/offer-availability/internal/adapters/inbound/http"
	inboundkafka "github.com/claudioed/offer-availability/internal/adapters/inbound/kafka"
	"github.com/claudioed/offer-availability/internal/application/usecases"
	"github.com/claudioed/offer-availability/internal/testing/kafkatest"
)

// blockedNodeUseCase holds every node event until release is closed.
type blockedNodeUseCase struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (u *blockedNodeUseCase) Execute(ctx context.Context, _ usecases.NodeEvent) error {
	u.once.Do(func() { close(u.entered) })
	select {
	case <-u.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func readyzBody(t *testing.T, base string) (int, []string) {
	t.Helper()
	resp, err := http.Get(base + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Status   string   `json:"status"`
		Degraded []string `json:"degraded"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("readyz body: %v", err)
	}
	return resp.StatusCode, body.Degraded
}

func TestABlockedConsumerLeavesReadyzAt200ButDegraded(t *testing.T) {
	const staleAfter = time.Second
	kafkatest.SetBrokersEnv(t)
	brokers := kafkatest.BrokerList(t)

	// A node event to consume; the handler below never returns until released.
	kafkatest.Produce(t, inboundkafka.NodeTopic, nodeEvent("evt-staleness-1", "NodeRegistered", "node-staleness-probe", "", time.Now().UTC().Format(time.RFC3339)))

	uc := &blockedNodeUseCase{entered: make(chan struct{}), release: make(chan struct{})}
	consumer := inboundkafka.NewNodeConsumer(brokerList(brokers), fmt.Sprintf("offer-availability-staleness-%d", time.Now().UnixNano()), uc, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- consumer.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-uc.release:
		default:
			close(uc.release)
		}
		<-done
		_ = consumer.Close()
	})

	// The real /readyz gate: Postgres stubbed, the REAL Kafka broker check, the real signals.
	readiness := newReadiness(func(context.Context) error { return nil }, brokers)
	if err := wireConsumerStaleness(readiness, staleAfter, consumer.Progress()); err != nil {
		t.Fatal(err)
	}
	router, err := inboundhttp.NewRouter(&inboundhttp.Server{
		Readiness: readiness, Logger: slog.Default(),
		Idempotency: func(string) func(http.Handler) http.Handler { return func(h http.Handler) http.Handler { return h } },
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	select {
	case <-uc.entered:
	case <-time.After(90 * time.Second):
		t.Fatal("the consumer never fetched the event")
	}
	// Blocked in the handler: STILL 200 (Kafka and the drain gate are fine), degraded
	// once the message has been in flight for staleAfter (or earlier if the backlog the
	// group replays is old). The fresh/idle cases are proved by the unit tests.
	deadline := time.Now().Add(30 * time.Second)
	for {
		code, degraded := readyzBody(t, srv.URL)
		if code != http.StatusOK {
			t.Fatalf("a stuck consumer must not make /readyz fail: %d", code)
		}
		if slices.Equal(degraded, []string{"node-topology-consumer"}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never degraded; progress = %+v", consumer.Progress().Snapshot())
		}
		time.Sleep(200 * time.Millisecond)
	}
	// Unblocked: it commits, and /readyz is clean again once the catch-up grace is over.
	close(uc.release)
	deadline = time.Now().Add(60 * time.Second)
	for {
		code, degraded := readyzBody(t, srv.URL)
		if code == http.StatusOK && len(degraded) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("never recovered: %d %v progress = %+v", code, degraded, consumer.Progress().Snapshot())
		}
		time.Sleep(200 * time.Millisecond)
	}
}
