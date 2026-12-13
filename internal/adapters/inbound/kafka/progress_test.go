package kafka

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

// stepClock is a settable clock for Progress.
type stepClock struct {
	mu sync.Mutex
	t  time.Time
}

func newStepClock() *stepClock { return &stepClock{t: time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)} }

func (c *stepClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *stepClock) advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func newTestProgress() (*Progress, *stepClock) {
	clk := newStepClock()
	p := NewProgress("node-topology")
	p.now = clk.now
	return p, clk
}

const staleAfter = 2 * time.Minute

func wantStale(t *testing.T, p *Progress, want bool) string {
	t.Helper()
	stale, detail := p.Stale(staleAfter)
	if stale != want {
		t.Fatalf("Stale = %v (%q), want %v; snapshot %+v", stale, detail, want, p.Snapshot())
	}
	return detail
}

func TestProgressSnapshotAcrossFetchHandleCommitAndIdle(t *testing.T) {
	p, clk := newTestProgress()
	if s := p.Snapshot(); s.Name != "node-topology" || s.Phase != PhaseFetching || s.Lag != 0 || s.FetchFailures != 0 {
		t.Fatalf("fresh = %+v", s)
	}
	p.OnFetch(kafkago.Message{Time: clk.now().Add(-30 * time.Second)})
	clk.advance(10 * time.Second)
	s := p.Snapshot()
	if s.Phase != PhaseHandling || s.HeadAge != 40*time.Second || s.InFlightFor != 10*time.Second || s.Lag != 40*time.Second {
		t.Fatalf("handling = %+v", s)
	}
	p.OnHandled()
	clk.advance(time.Second)
	if s := p.Snapshot(); s.Phase != PhaseCommitting || s.InFlightFor != 11*time.Second {
		t.Fatalf("committing = %+v", s)
	}
	p.OnCommit()
	assertJustCommitted(t, p, clk)
}

func assertJustCommitted(t *testing.T, p *Progress, clk *stepClock) {
	t.Helper()
	s := p.Snapshot()
	if s.Phase != PhaseFetching || s.InFlightFor != 0 || s.HeadAge != 0 || s.SinceCommit != 0 {
		t.Fatalf("committed = %+v", s)
	}
	// Right after a commit the consumer is still counted as behind by what it
	// just worked through, so a catch-up does not flicker between messages ...
	if s.Lag != 41*time.Second {
		t.Fatalf("lag right after the commit = %v, want 41s", s.Lag)
	}
	// ... and once the grace is over it is idle.
	clk.advance(catchUpGrace + time.Second)
	if s := p.Snapshot(); s.Lag != 0 || s.SinceCommit != catchUpGrace+time.Second {
		t.Fatalf("idle = %+v", s)
	}
}

func TestProgressIdleTopicIsNeverStale(t *testing.T) {
	p, clk := newTestProgress()
	wantStale(t, p, false)
	// The last message ever consumed is ancient, the consumer is waiting in a fetch.
	p.OnFetch(kafkago.Message{Time: clk.now().Add(-72 * time.Hour)})
	p.OnHandled()
	p.OnCommit()
	clk.advance(24 * time.Hour)
	wantStale(t, p, false)
	if p.Lag() != 0 {
		t.Fatalf("an idle consumer lags %v", p.Lag())
	}
}

func TestProgressOldMessageInFlightIsStaleAndRecovers(t *testing.T) {
	p, clk := newTestProgress()
	p.OnFetch(kafkago.Message{Time: clk.now().Add(-10 * time.Minute)})
	detail := wantStale(t, p, true)
	if detail == "" {
		t.Fatal("a stale verdict carries its detail")
	}
	p.OnHandled()
	wantStale(t, p, true) // committing the old message is still behind
	p.OnCommit()
	p.OnFetch(kafkago.Message{Time: clk.now()}) // caught up: a fresh message
	wantStale(t, p, false)
	p.OnHandled()
	p.OnCommit()
	clk.advance(catchUpGrace + time.Second)
	wantStale(t, p, false)
}

func TestProgressBackToBackCatchUpStaysStaleBetweenMessages(t *testing.T) {
	p, clk := newTestProgress()
	p.OnFetch(kafkago.Message{Time: clk.now().Add(-time.Hour)})
	p.OnHandled()
	p.OnCommit()
	clk.advance(50 * time.Millisecond) // the next fetch has not returned yet
	wantStale(t, p, true)
	clk.advance(catchUpGrace) // nothing more arrived: the backlog is drained
	wantStale(t, p, false)
}

func TestProgressMessageStuckInRetryBeyondThresholdIsStale(t *testing.T) {
	p, clk := newTestProgress()
	p.OnFetch(kafkago.Message{Time: clk.now()}) // a FRESH message ...
	clk.advance(staleAfter - time.Second)
	wantStale(t, p, false)
	clk.advance(2 * time.Second) // ... that nobody got through for longer than the threshold
	if detail := wantStale(t, p, true); detail == "" {
		t.Fatal("no detail")
	}
	// A message without a broker timestamp is judged on the in-flight time only.
	q, qclk := newTestProgress()
	q.OnFetch(kafkago.Message{})
	if s := q.Snapshot(); s.HeadAge != 0 {
		t.Fatalf("zero timestamp: %+v", s)
	}
	qclk.advance(staleAfter + time.Second)
	wantStale(t, q, true)
	q.OnHandled()
	q.OnCommit()
	wantStale(t, q, false)
}

func TestProgressFutureTimestampIsNotNegativeLag(t *testing.T) {
	p, clk := newTestProgress()
	p.OnFetch(kafkago.Message{Time: clk.now().Add(time.Hour)}) // clock skew
	if s := p.Snapshot(); s.HeadAge != 0 || s.Lag != 0 {
		t.Fatalf("skew: %+v", s)
	}
}

func TestProgressFetchFailureStreak(t *testing.T) {
	p, clk := newTestProgress()
	p.OnFetchFailure()
	clk.advance(staleAfter / 2)
	p.OnFetchFailure()
	if s := p.Snapshot(); s.FetchFailures != 2 || s.FetchFailingFor != staleAfter/2 {
		t.Fatalf("streak = %+v", s)
	}
	wantStale(t, p, false)
	clk.advance(staleAfter/2 + time.Second)
	p.OnFetchFailure()
	wantStale(t, p, true)
	// A fetch that returns ends the streak.
	p.OnFetch(kafkago.Message{Time: clk.now()})
	p.OnHandled()
	p.OnCommit()
	if s := p.Snapshot(); s.FetchFailures != 0 || s.FetchFailingFor != 0 {
		t.Fatalf("after a fetch: %+v", s)
	}
	wantStale(t, p, false)
}

func TestProgressAStreakThatWentQuietIsAnIdleTopic(t *testing.T) {
	// One timed-out idle connection, then the retried fetch blocks without a
	// message: that is not a failing consumer however long it takes.
	p, clk := newTestProgress()
	p.OnFetchFailure()
	clk.advance(fetchRetryWindow + time.Second)
	wantStale(t, p, false)
	if s := p.Snapshot(); s.FetchFailingFor != 0 {
		t.Fatalf("quiet streak: %+v", s)
	}
}

func TestProgressNilIsSafeAndNeverStale(t *testing.T) {
	var p *Progress
	p.OnFetch(kafkago.Message{})
	p.OnFetchFailure()
	p.OnHandled()
	p.OnCommit()
	if stale, _ := p.Stale(time.Nanosecond); stale || p.Lag() != 0 || p.Snapshot() != (ProgressSnapshot{}) || p.Name() != "" {
		t.Fatal("nil Progress is inert")
	}
}

// consumeLoop feeds its Progress: a handler that blocks leaves the message in
// flight (and stale once the threshold passes); an unblocked loop commits.
func TestConsumeLoopReportsProgress(t *testing.T) {
	p, clk := newTestProgress()
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	rd := &fakeReader{msgs: []kafkago.Message{{Offset: 1, Time: clk.now().Add(-time.Hour)}}}
	loop := consumeLoop{
		reader: rd, logger: discard(), name: "test", progress: p,
		handle: func(context.Context, kafkago.Message) error {
			entered <- struct{}{}
			<-release
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- loop.run(ctx) }()
	<-entered
	if s := p.Snapshot(); s.Phase != PhaseHandling {
		t.Fatalf("while handling: %+v", s)
	}
	wantStale(t, p, true)
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for len(rd.commits()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	clk.advance(catchUpGrace + time.Second)
	for p.Snapshot().Phase != PhaseFetching && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	wantStale(t, p, false)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v", err)
	}
}

func TestConsumeLoopReportsFetchFailuresAndDeadLetteredPoisonAsProgress(t *testing.T) {
	p, _ := newTestProgress()
	stall := &timeoutError{}
	rd := &fakeReader{fetchErrs: []error{stall, stall}, msgs: []kafkago.Message{{Offset: 3}}}
	var dlq []int64
	loop := consumeLoop{
		reader: rd, logger: discard(), name: "test", progress: p,
		sleep:       func(context.Context, time.Duration) error { return nil },
		handle:      func(context.Context, kafkago.Message) error { return errPoison },
		maxAttempts: 3,
		deadLetter: func(_ context.Context, m kafkago.Message, _ error) error {
			if s := p.Snapshot(); s.Phase != PhaseHandling {
				t.Errorf("dead-lettering is still in flight: %+v", s)
			}
			dlq = append(dlq, m.Offset)
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- loop.run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for len(rd.commits()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if len(dlq) != 1 || dlq[0] != 3 || len(rd.commits()) != 1 {
		t.Fatalf("dlq %v commits %v", dlq, rd.commits())
	}
	// The poison message was dead-lettered and committed: that is progress.
	if s := p.Snapshot(); s.FetchFailures != 0 || s.Phase != PhaseFetching {
		t.Fatalf("after the poison message: %+v", s)
	}
}

// timeoutError is a net.Error whose Timeout() is true: a transient fetch error.
type timeoutError struct{}

func (*timeoutError) Error() string   { return "i/o timeout" }
func (*timeoutError) Timeout() bool   { return true }
func (*timeoutError) Temporary() bool { return true }

func TestConsumersExposeTheirProgress(t *testing.T) {
	n := NewNodeConsumer([]string{"127.0.0.1:1"}, "g", &recordingUseCase{}, nil)
	s := NewSellerConsumer([]string{"127.0.0.1:1"}, "g", nil, nil, nil, nil)
	r := NewReturnsConsumer([]string{"127.0.0.1:1"}, "g", nil, nil, nil)
	for want, got := range map[string]*Progress{"node-topology": n.Progress(), "seller-inbound": s.Progress(), "customer-returns": r.Progress()} {
		if got == nil || got.Name() != want {
			t.Errorf("Progress of %s = %v", want, got)
		}
	}
	_ = n.Close()
	_ = s.Close()
	_ = r.Close()
	// A hand-built consumer gets its Progress on first use, the same one every time.
	hand := &NodeConsumer{}
	first, second := hand.Progress(), hand.Progress()
	if first == nil || first != second || first.Name() != "node-topology" {
		t.Fatal("a hand-built consumer has a stable Progress")
	}
}
