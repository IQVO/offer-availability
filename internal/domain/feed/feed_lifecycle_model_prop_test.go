package feed

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/listing"
	"github.com/claudioed/offer-availability/internal/domain/shared"
)

// fmModel is the independent model of one InventoryFeed's lifecycle (G23, A11): the state
// enum, what the last (re)submission said, the counters of an APPLIED feed, the failure code
// of a FAILED one, the two instants and the version. It never reads the aggregate back.
type fmModel struct {
	state      State
	full       bool
	asOf       time.Time
	lines      int
	applied    int
	stale      int
	zeroed     int
	failure    string
	receivedAt time.Time
	appliedAt  time.Time
	version    int64
}

func (m fmModel) snapshot() Snapshot {
	return Snapshot{
		ID: "feed-1", NodeID: "node-1", FullUpdate: m.full, AsOf: m.asOf, LineCount: m.lines, State: m.state,
		AppliedCount: m.applied, StaleCount: m.stale, ZeroedCount: m.zeroed, FailureCode: m.failure,
		ReceivedAt: m.receivedAt, AppliedAt: m.appliedAt, Version: m.version,
	}
}

type fmHarness struct {
	f   *InventoryFeed
	m   fmModel
	now time.Time
	cov *modelCoverage
}

// tick advances the caller's clock by a minute plus a sub-microsecond part the aggregate
// must truncate away (A21).
func (h *fmHarness) tick(t *rapid.T) time.Time {
	h.now = h.now.Add(time.Minute)
	return h.now.Add(time.Duration(rapid.IntRange(0, 999).Draw(t, "ns")))
}

// drawSub draws a valid submission: lines lst-0.. with quantity 1 (the lifecycle does not
// read them), for feed-1 on node-1 unless the generator picks the wrong id or node.
func drawSub(t *rapid.T, id ID, node listing.NodeID) Submission {
	full := rapid.Bool().Draw(t, "full")
	n := rapid.IntRange(0, 3).Draw(t, "lines")
	if n == 0 && !full {
		n = 1
	}
	lines := make([]Line, n)
	for i := range lines {
		lines[i] = Line{ListingID: listing.ID(fmt.Sprintf("lst-%d", i)), Qty: 1, Basis: listing.BasisPhysical}
	}
	asOf := propEpoch.Add(time.Duration(rapid.IntRange(1, 60).Draw(t, "asOfMin"))*time.Minute + time.Duration(rapid.IntRange(0, 999).Draw(t, "asOfNs")))
	sub, err := NewSubmission(id, node, full, asOf, lines)
	if err != nil {
		t.Fatalf("NewSubmission: %v", err)
	}
	return sub
}

// expect checks one command against the model: a refusal must be the predicted error and
// change nothing; an accepted command lets the model apply its own update.
func (h *fmHarness) expect(t *rapid.T, what string, got, want error, apply func()) {
	before := h.f.Snapshot()
	switch {
	case want != nil && !errors.Is(got, want):
		t.Fatalf("%s from %s: error %v, want %v", what, h.m.state, got, want)
	case want != nil:
		if h.f.Snapshot() != before {
			t.Fatalf("%s: a refused command changed the feed", what)
		}
		h.cov.hit(what + "-refused")
	case got != nil:
		t.Fatalf("%s from %s: unexpected error %v", what, h.m.state, got)
	default:
		apply()
		h.cov.hit(what + "-ok")
	}
}

func (h *fmHarness) wantReceived() error {
	if h.m.state != StateReceived {
		return shared.ErrIllegalTransition
	}
	return nil
}

func (h *fmHarness) resubmit(t *rapid.T) {
	sub := drawSub(t, rapid.SampledFrom([]ID{"feed-1", "feed-1", "feed-1", "feed-2"}).Draw(t, "id"),
		rapid.SampledFrom([]listing.NodeID{"node-1", "node-1", "node-1", "node-2"}).Draw(t, "node"))
	now := h.tick(t)
	var want error
	switch {
	case h.m.state == StateApplied || h.m.state == StateSuperseded:
		want = ErrFeedAlreadyApplied
	case h.m.state == StateReceived:
		want = shared.ErrIllegalTransition
	case sub.ID != "feed-1" || sub.NodeID != "node-1":
		want = shared.ErrValidation
	}
	h.expect(t, "resubmit", h.f.Resubmit(sub, now), want, func() {
		h.m = fmModel{state: StateReceived, full: sub.Full, asOf: sub.AsOf, lines: len(sub.Lines),
			receivedAt: now.Truncate(time.Microsecond), version: h.m.version + 1}
	})
}

// drawResult draws the counters Apply can produce: every line applied or stale, zeroing
// only for a full feed.
func (h *fmHarness) drawResult(t *rapid.T) Result {
	applied := rapid.IntRange(0, h.m.lines).Draw(t, "applied")
	res := Result{Applied: applied, Stale: h.m.lines - applied}
	if h.m.full {
		res.Zeroed = rapid.IntRange(0, 3).Draw(t, "zeroed")
	}
	return res
}

func (h *fmHarness) markApplied(t *rapid.T) {
	res, now := h.drawResult(t), h.tick(t)
	events, err := h.f.MarkApplied(res, now)
	h.expect(t, "applied", err, h.wantReceived(), func() {
		at := now.Truncate(time.Microsecond)
		h.m.state, h.m.applied, h.m.stale, h.m.zeroed, h.m.appliedAt = StateApplied, res.Applied, res.Stale, res.Zeroed, at
		h.m.version++
		want := []shared.Event{InventoryFeedApplied{
			Header: shared.Header{Version: h.m.version, At: at}, FeedID: "feed-1", NodeID: "node-1",
			FullUpdate: h.m.full, LineCount: h.m.lines, AppliedAt: at,
		}}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("MarkApplied events %+v, want %+v", events, want)
		}
	})
	if err != nil && len(events) != 0 {
		t.Fatalf("a refused MarkApplied raised %d events", len(events))
	}
}

func (h *fmHarness) markFailed(t *rapid.T) {
	causes := []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: lst-9", ErrListingNotOnNode), CodeListingNotOnNode},
		{fmt.Errorf("line 2: %w", listing.ErrNegativeAvailability), CodeNegativeAvailability},
		{listing.ErrStaleAvailability, ""},
		{errors.New("boom"), ""},
		{nil, ""},
	}
	c := causes[rapid.IntRange(0, len(causes)-1).Draw(t, "cause")]
	want := h.wantReceived()
	if want == nil && c.code == "" {
		want = shared.ErrValidation
	}
	h.expect(t, "failed", h.f.MarkFailed(c.err), want, func() {
		h.m.state, h.m.failure = StateFailed, c.code
		h.m.version++
	})
}

func (h *fmHarness) markSuperseded(t *rapid.T) {
	h.expect(t, "superseded", h.f.MarkSuperseded(), h.wantReceived(), func() {
		h.m.state = StateSuperseded
		h.m.version++
	})
}

// apply runs Apply with a submission that matches the feed or differs in one field, over
// freshly created listings for its lines (one of them possibly missing or on another
// node): it never changes the feed, refuses a feed that is not RECEIVED or a submission
// that is not the recorded one, refuses a line whose listing is not on the node, and
// otherwise applies every line (a never-fed listing is never stale) and zeroes nothing.
func (h *fmHarness) apply(t *rapid.T) {
	sub := h.matching()
	switch rapid.IntRange(0, 9).Draw(t, "differ") {
	case 0:
		sub.ID = "feed-2"
	case 1:
		sub.NodeID = "node-2"
	case 2:
		sub.Full = !sub.Full
	case 3:
		sub.AsOf = sub.AsOf.Add(time.Microsecond)
	case 4:
		sub.Lines = append(sub.Lines, Line{ListingID: "lst-x", Qty: 1, Basis: listing.BasisPhysical})
	}
	loaded, offNode := fmListings(t, h.m.lines)
	want := h.wantReceived()
	switch {
	case want != nil:
	case !reflect.DeepEqual(sub, h.matching()):
		want = shared.ErrValidation
	case offNode:
		want = ErrListingNotOnNode
	}
	res, err := h.f.Apply(sub, loaded, h.now)
	h.expect(t, "apply", err, want, func() {
		if res.Applied != h.m.lines || res.Stale != 0 || res.Zeroed != 0 || len(res.Changed) != h.m.lines || len(res.Events) != h.m.lines {
			t.Fatalf("Apply of %d fresh lines = %+v", h.m.lines, res)
		}
	})
}

// fmListings creates the listings lst-0..n-1 of node-1; in a third of the runs one of them
// is missing or on node-2 (offNode reports it).
func fmListings(t *rapid.T, n int) (map[listing.ID]*listing.Listing, bool) {
	out := make(map[listing.ID]*listing.Listing, n)
	bad := -1
	if n > 0 && rapid.IntRange(0, 2).Draw(t, "spoil") == 0 {
		bad = rapid.IntRange(0, n-1).Draw(t, "spoiled")
	}
	for i := range n {
		id, node := listing.ID(fmt.Sprintf("lst-%d", i)), listing.NodeID("node-1")
		if i == bad && rapid.Bool().Draw(t, "missing") {
			continue
		}
		if i == bad {
			node = "node-2"
		}
		l, _, err := listing.Create(id, "item-1", node, listing.Sellability{NodeActive: true}, propEpoch)
		if err != nil {
			t.Fatalf("listing.Create: %v", err)
		}
		out[id] = l
	}
	return out, bad >= 0
}

func (h *fmHarness) matching() Submission {
	sub := Submission{ID: "feed-1", NodeID: "node-1", Full: h.m.full, AsOf: h.m.asOf, Lines: make([]Line, h.m.lines)}
	for i := range sub.Lines {
		sub.Lines[i] = Line{ListingID: listing.ID(fmt.Sprintf("lst-%d", i)), Qty: 1, Basis: listing.BasisPhysical}
	}
	return sub
}

// fmBreaks each break one Restore invariant of a valid snapshot.
var fmBreaks = []func(s *Snapshot){
	func(s *Snapshot) { s.ID = "bad id" },
	func(s *Snapshot) { s.NodeID = "" },
	func(s *Snapshot) { s.State = "DONE" },
	func(s *Snapshot) { s.AsOf = time.Time{} },
	func(s *Snapshot) { s.ReceivedAt = time.Time{} },
	func(s *Snapshot) { s.LineCount = -1 },
	func(s *Snapshot) { s.LineCount = MaxLines + 1 },
	func(s *Snapshot) {
		s.LineCount, s.FullUpdate, s.AppliedCount, s.StaleCount, s.ZeroedCount = 0, false, 0, 0, 0
	},
	func(s *Snapshot) { s.Version = 0 },
	func(s *Snapshot) { s.AppliedCount = -1 },
	func(s *Snapshot) { s.StaleCount = -1 },
	func(s *Snapshot) { s.ZeroedCount = -1 },
	func(s *Snapshot) { s.StaleCount = s.LineCount - s.AppliedCount + 1 },
	func(s *Snapshot) { // counters on a feed that is not APPLIED, or zeroing on a partial one
		if s.State != StateApplied {
			s.FullUpdate, s.ZeroedCount = true, 1
			return
		}
		s.FullUpdate, s.ZeroedCount, s.LineCount = false, s.ZeroedCount+1, s.LineCount+1
	},
	func(s *Snapshot) { // appliedAt set exactly when APPLIED
		if s.AppliedAt.IsZero() {
			s.AppliedAt = s.ReceivedAt
		} else {
			s.AppliedAt = time.Time{}
		}
	},
	func(s *Snapshot) { // a valid failure code exactly when FAILED
		switch {
		case s.State != StateFailed:
			s.FailureCode = CodeListingNotOnNode
		case s.FailureCode == CodeListingNotOnNode:
			s.FailureCode = ""
		default:
			s.FailureCode = "ErrBoom"
		}
	},
}

// corrupt: Restore refuses a snapshot that breaks exactly one invariant.
func (h *fmHarness) corrupt(t *rapid.T) {
	i := rapid.IntRange(0, len(fmBreaks)-1).Draw(t, "break")
	s := h.m.snapshot()
	fmBreaks[i](&s)
	if f, err := Restore(s); !errors.Is(err, shared.ErrInvalidSnapshot) || f != nil {
		t.Fatalf("break %d: Restore(%+v) = %v, %v; want ErrInvalidSnapshot", i, s, f, err)
	}
	h.cov.hit("corrupt-ok")
}

func (h *fmHarness) check(t *rapid.T) {
	want := h.m.snapshot()
	if got := h.f.Snapshot(); got != want {
		t.Fatalf("feed\n got %+v\nwant %+v", got, want)
	}
	got := [...]any{h.f.ID(), h.f.NodeID(), h.f.Full(), h.f.AsOf(), h.f.LineCount(), h.f.State(), h.f.FailureCode(), h.f.Version()}
	if got != [...]any{ID("feed-1"), listing.NodeID("node-1"), h.m.full, h.m.asOf, h.m.lines, h.m.state, h.m.failure, h.m.version} {
		t.Fatalf("getters %v disagree with the model %+v", got, h.m)
	}
	back, err := Restore(want)
	if err != nil || back.Snapshot() != want {
		t.Fatalf("Restore(Snapshot()) = %v; %+v vs %+v", err, back, want)
	}
}

func runFeedLifecycleModel(t *rapid.T, cov *modelCoverage) {
	h := &fmHarness{now: propEpoch, cov: cov}
	sub := drawSub(t, "feed-1", "node-1")
	now := h.tick(t)
	h.f = Receive(sub, now)
	h.m = fmModel{state: StateReceived, full: sub.Full, asOf: sub.AsOf, lines: len(sub.Lines), receivedAt: now.Truncate(time.Microsecond), version: 1}
	cov.repeat(t, map[string]func(*rapid.T){
		"resubmit": h.resubmit, "applied": h.markApplied, "failed": h.markFailed,
		"superseded": h.markSuperseded, "apply": h.apply, "corrupt": h.corrupt,
	}, h.check, func() string { return string(h.m.state) })
}

// TestFeedLifecycleModelProp drives one InventoryFeed through random Resubmit / MarkApplied /
// MarkFailed / MarkSuperseded / Apply sequences, legal and illegal for the current state,
// against an independent model of G23 and A11; every step checks the snapshot, the getters,
// the InventoryFeedApplied event and the Restore(Snapshot()) round trip.
func TestFeedLifecycleModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runFeedLifecycleModel(t, nil) })
}

// TestFeedLifecycleModelPropCoverage: the generator reaches every state, and every command
// both succeeds and is refused.
func TestFeedLifecycleModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runFeedLifecycleModel(t, cov) })
	cov.require(t, []string{string(StateReceived), string(StateApplied), string(StateFailed), string(StateSuperseded)},
		"resubmit-ok", "resubmit-refused", "applied-ok", "applied-refused", "failed-ok", "failed-refused",
		"superseded-ok", "superseded-refused", "apply-ok", "apply-refused", "corrupt-ok")
}
