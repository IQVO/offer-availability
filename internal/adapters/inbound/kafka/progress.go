package kafka

import (
	"fmt"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

// Phases a consumer loop reports (ProgressSnapshot.Phase).
const (
	// PhaseFetching: waiting in FetchMessage. A quiet topic sits here forever,
	// which is healthy: an idle topic is never stale.
	PhaseFetching = "fetching"
	// PhaseHandling: a fetched message is being handled (retries and the
	// dead-letter publish included).
	PhaseHandling = "handling"
	// PhaseCommitting: handled, its offset is being committed (retried forever).
	PhaseCommitting = "committing"
)

const (
	// catchUpGrace keeps the lag of the message just committed visible this
	// long, so a consumer working through a backlog does not flicker between
	// "behind" and "idle" in the instant before the next fetch returns. Once
	// nothing arrives for this long the backlog is drained.
	catchUpGrace = 5 * time.Second
	// fetchRetryWindow bounds how recent the last failed fetch must be for the
	// streak to still count: a retried fetch that then blocks without an error
	// is a quiet topic, not a failing broker (the retry backoff is capped at
	// DefaultRetryMax).
	fetchRetryWindow = 2 * DefaultRetryMax
)

// Progress is what one consumer loop is doing, kept in memory only, so the
// composition root can tell a loop that is ALIVE BUT BEHIND OR STUCK from a
// healthy one without any new dependency (ADR 0017). The loop reports into it
// (OnFetch, OnFetchFailure, OnHandled, OnCommit); readiness and the lag gauge
// read it (Stale, Lag, Snapshot). Every method is safe for concurrent use and
// on a nil *Progress, where reporting does nothing and the consumer never
// looks stale.
//
// What it can tell: the broker timestamp of the message in flight is older
// than the threshold (a backlog, head-of-line), the message has been in flight
// longer than the threshold (stuck in the handler, the dead-letter publish or
// the offset commit), or fetches have been failing for longer than the
// threshold. What it cannot tell: a reader wedged without ever returning from
// FetchMessage looks like an idle topic, because only local data is read.
type Progress struct {
	mu   sync.Mutex
	name string
	now  func() time.Time // test hook

	phase    string
	msgTime  time.Time // broker timestamp of the message in flight (zero = unknown)
	since    time.Time // when the message in flight was fetched
	commitAt time.Time // last successful commit
	// commitLag is how far behind the last committed message was when it was committed.
	commitLag time.Duration

	failures     int
	failingSince time.Time // first failed fetch of the streak
	lastFailure  time.Time
}

// NewProgress returns the Progress of the consumer called name.
func NewProgress(name string) *Progress {
	return &Progress{name: name, now: time.Now, phase: PhaseFetching}
}

// progressHolder gives a consumer its Progress on first use, so one built as a
// struct literal (as the tests do) has it too.
type progressHolder struct {
	once sync.Once
	p    *Progress
}

func (h *progressHolder) get(name string) *Progress {
	h.once.Do(func() { h.p = NewProgress(name) })
	return h.p
}

// Name is the consumer's short name ("node-topology"); "" on nil.
func (p *Progress) Name() string {
	if p == nil {
		return ""
	}
	return p.name
}

// OnFetch records that msg was fetched: it is now in flight. A fetch ends a
// failure streak.
func (p *Progress) OnFetch(msg kafkago.Message) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.phase, p.msgTime, p.since = PhaseHandling, msg.Time, p.now()
	p.failures, p.failingSince, p.lastFailure = 0, time.Time{}, time.Time{}
}

// OnFetchFailure records one transient fetch failure.
func (p *Progress) OnFetchFailure() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if p.failures == 0 {
		p.failingSince = now
	}
	p.failures++
	p.lastFailure = now
}

// OnHandled records that the message in flight was handled (applied,
// skipped or dead-lettered): only its offset commit is left.
func (p *Progress) OnHandled() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.phase = PhaseCommitting
}

// OnCommit records that the offset of the message in flight was committed: the
// loop is back to waiting for the next fetch.
func (p *Progress) OnCommit() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.commitAt, p.commitLag = now, 0
	if !p.msgTime.IsZero() {
		p.commitLag = max(now.Sub(p.msgTime), 0)
	}
	p.phase, p.msgTime, p.since = PhaseFetching, time.Time{}, time.Time{}
}

// ProgressSnapshot is a point-in-time copy of a Progress.
type ProgressSnapshot struct {
	Name  string
	Phase string
	// HeadAge is how old the message in flight is by its broker timestamp (0
	// when none is in flight or it carries no timestamp).
	HeadAge time.Duration
	// InFlightFor is how long the message in flight has been in flight.
	InFlightFor time.Duration
	// SinceCommit is the time since the last commit (0 before the first).
	SinceCommit time.Duration
	// FetchFailures and FetchFailingFor describe the current failure streak.
	FetchFailures   int
	FetchFailingFor time.Duration
	// Lag is how far behind the consumer is: the larger of HeadAge, InFlightFor
	// and FetchFailingFor, or the lag of the message just committed during the
	// catch-up grace. 0 for an idle consumer.
	Lag time.Duration
}

// Snapshot reads the current state (the zero value on nil).
func (p *Progress) Snapshot() ProgressSnapshot {
	if p == nil {
		return ProgressSnapshot{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	s := ProgressSnapshot{Name: p.name, Phase: p.phase, FetchFailures: p.failures}
	if p.phase != PhaseFetching {
		s.InFlightFor = max(now.Sub(p.since), 0)
		if !p.msgTime.IsZero() {
			s.HeadAge = max(now.Sub(p.msgTime), 0)
		}
		s.Lag = max(s.HeadAge, s.InFlightFor)
	}
	if !p.commitAt.IsZero() {
		s.SinceCommit = max(now.Sub(p.commitAt), 0)
		if p.phase == PhaseFetching && s.SinceCommit <= catchUpGrace {
			s.Lag = p.commitLag + s.SinceCommit
		}
	}
	if p.failures > 0 && now.Sub(p.lastFailure) <= fetchRetryWindow {
		s.FetchFailingFor = max(now.Sub(p.failingSince), 0)
		s.Lag = max(s.Lag, s.FetchFailingFor)
	}
	return s
}

// Lag is Snapshot().Lag: the gauge availability.consumer.lag_seconds.
func (p *Progress) Lag() time.Duration { return p.Snapshot().Lag }

// Stale reports whether the consumer is behind or stuck by more than after,
// with a one-line reason. An idle consumer is never stale. A non-positive
// after disables the check.
func (p *Progress) Stale(after time.Duration) (bool, string) {
	s := p.Snapshot()
	if after <= 0 || s.Lag <= after {
		return false, ""
	}
	switch {
	case s.FetchFailingFor > after:
		return true, fmt.Sprintf("%d consecutive fetch failures over %s", s.FetchFailures, s.FetchFailingFor.Round(time.Second))
	case s.Phase != PhaseFetching && s.InFlightFor > after:
		return true, fmt.Sprintf("one message stuck in %s for %s", s.Phase, s.InFlightFor.Round(time.Second))
	default:
		return true, fmt.Sprintf("behind by %s (phase %s)", s.Lag.Round(time.Second), s.Phase)
	}
}
