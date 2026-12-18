package listing

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared"
)

var propBase = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// propHarness drives ONE Listing with random commands and checks every outcome against an
// independent model of the documented rules: the check order of each command, "a refused
// command changes nothing", "a successful one moves exactly what it documents", and the
// invariants that must hold after every step (quantity range, state/reason pairing,
// DISCONTINUED is final, asOf never moves backwards, the version counts the changes).
type propHarness struct {
	l *Listing
	// model state not readable from the aggregate
	changes       int64     // successful state-changing commands since Create
	everDisc      bool      // the listing was ever SUPPRESSED for DISCONTINUED
	highWaterAsOf time.Time // the latest asOf the listing ever held
}

func propSellability(t *rapid.T) Sellability {
	return Sellability{
		NodeActive:       rapid.Bool().Draw(t, "nodeActive"),
		ItemDiscontinued: rapid.Bool().Draw(t, "itemDiscontinued"),
		OwnerSuspended:   rapid.Bool().Draw(t, "ownerSuspended"),
	}
}

func propInstant(t *rapid.T, label string) time.Time {
	m := rapid.IntRange(-1, 12).Draw(t, label)
	if m < 0 {
		return time.Time{}
	}
	return propBase.Add(time.Duration(m) * time.Minute)
}

func propQty(t *rapid.T, label string) int {
	return rapid.OneOf(rapid.IntRange(-3, 40), rapid.IntRange(MaxQty-3, MaxQty+3)).Draw(t, label)
}

func propBasis(t *rapid.T) Basis {
	return rapid.SampledFrom([]Basis{BasisPhysical, BasisThroughputConstrained, BasisUnknown, "", "BOGUS"}).Draw(t, "basis")
}

func propRef(t *rapid.T, label string) string {
	return rapid.SampledFrom([]string{"feed-1", "feed-2", "ret-9", "", "bad id"}).Draw(t, label)
}

// attempt runs one command. want is the error the model expects (nil = success). A refused
// command must leave the snapshot untouched and raise nothing; a successful one raises events
// whose version is the listing's new version.
func (h *propHarness) attempt(t *rapid.T, what string, want error, op func() ([]shared.Event, error)) []shared.Event {
	before := h.l.Snapshot()
	events, err := op()
	if want != nil {
		if !errors.Is(err, want) {
			t.Fatalf("%s: got error %v, want %v", what, err, want)
		}
		if h.l.Snapshot() != before || len(events) != 0 {
			t.Fatalf("%s: a refused command changed the listing or raised events: %+v -> %+v (%d events)", what, before, h.l.Snapshot(), len(events))
		}
		return nil
	}
	if err != nil {
		t.Fatalf("%s: unexpected error %v", what, err)
	}
	for _, ev := range events {
		if ev.AggregateVersion() != h.l.Version() || ev.SubjectID() != string(h.l.ID()) {
			t.Fatalf("%s: event %T has version %d / subject %q, the listing is at version %d", what, ev, ev.AggregateVersion(), ev.SubjectID(), h.l.Version())
		}
	}
	if len(events) > 0 {
		h.changes++
		if h.l.Version() != before.Version+1 {
			t.Fatalf("%s: version %d -> %d, want one step", what, before.Version, h.l.Version())
		}
	} else if h.l.Snapshot() != before {
		t.Fatalf("%s: no events but the listing changed: %+v -> %+v", what, before, h.l.Snapshot())
	}
	return events
}

// applyWant is the model of ApplyAvailability's documented check order (A9).
func applyWant(cur Availability, qty int, basis Basis, asOf time.Time, feedID string) error {
	switch {
	case !basis.Valid() || asOf.IsZero() || !shared.ValidID(feedID), qty > MaxQty:
		return shared.ErrValidation
	case qty < 0:
		return ErrNegativeAvailability
	case !cur.AsOf.IsZero() && !asOf.After(cur.AsOf):
		return ErrStaleAvailability
	}
	return nil
}

func (h *propHarness) apply(t *rapid.T) {
	qty, basis, asOf, feed := propQty(t, "qty"), propBasis(t), propInstant(t, "asOf"), propRef(t, "feed")
	cur, state, reason := h.l.Availability(), h.l.State(), h.l.Reason()
	want := applyWant(cur, qty, basis, asOf, feed)
	events := h.attempt(t, "ApplyAvailability", want, func() ([]shared.Event, error) {
		return h.l.ApplyAvailability(qty, basis, asOf, feed, propBase)
	})
	if want != nil {
		return
	}
	if got := h.l.Availability(); got != (Availability{Qty: qty, Basis: basis, AsOf: asOf, FeedID: feed}) || len(events) != 1 {
		t.Fatalf("ApplyAvailability: availability %+v after applying %d/%s/%v/%s", got, qty, basis, asOf, feed)
	}
	if h.l.State() != state || h.l.Reason() != reason {
		t.Fatalf("ApplyAvailability changed the state (A8): %s/%s -> %s/%s", state, reason, h.l.State(), h.l.Reason())
	}
}

func (h *propHarness) zeroOut(t *rapid.T) {
	asOf, feed := propInstant(t, "asOf"), propRef(t, "feed")
	cur := h.l.Availability()
	var want error
	if cur.Qty != 0 {
		want = applyWant(cur, 0, cur.Basis, asOf, feed)
	}
	events := h.attempt(t, "ZeroOut", want, func() ([]shared.Event, error) { return h.l.ZeroOut(asOf, feed, propBase) })
	if want != nil {
		return
	}
	if cur.Qty == 0 {
		if len(events) != 0 {
			t.Fatalf("ZeroOut of a listing at 0 raised %d events", len(events))
		}
		return
	}
	if got := h.l.Availability(); got != (Availability{Qty: 0, Basis: cur.Basis, AsOf: asOf, FeedID: feed}) {
		t.Fatalf("ZeroOut: availability %+v from %+v", got, cur)
	}
}

func (h *propHarness) restock(t *rapid.T) {
	qty, at, ref := propQty(t, "qty"), propInstant(t, "at"), propRef(t, "ref")
	cur, state, reason := h.l.Availability(), h.l.State(), h.l.Reason()
	var want error
	if qty <= 0 || at.IsZero() || !shared.ValidID(ref) || (qty > 0 && cur.Qty > MaxQty-qty) {
		want = shared.ErrValidation
	}
	events := h.attempt(t, "Restock", want, func() ([]shared.Event, error) { return h.l.Restock(qty, at, ref, propBase) })
	if want != nil {
		return
	}
	got := h.l.Availability()
	wantAv := Availability{Qty: cur.Qty + qty, Basis: cur.Basis, AsOf: cur.AsOf, FeedID: cur.FeedID}
	if cur.AsOf.IsZero() || at.After(cur.AsOf) {
		wantAv.AsOf, wantAv.FeedID = at, ref
	}
	if got != wantAv || len(events) != 1 {
		t.Fatalf("Restock %d at %v by %s: availability %+v, want %+v", qty, at, ref, got, wantAv)
	}
	if h.l.State() != state || h.l.Reason() != reason {
		t.Fatalf("Restock changed the state (A8): %s/%s -> %s/%s", state, reason, h.l.State(), h.l.Reason())
	}
}

func (h *propHarness) suppress(t *rapid.T) {
	reason := rapid.SampledFrom([]Reason{ReasonOwnerSuspended, ReasonNodeNotSellable, ReasonDiscontinued, "", "BOGUS"}).Draw(t, "reason")
	var want error
	switch {
	case !reason.Valid():
		want = shared.ErrValidation
	case h.l.State() == StateSuppressed && !reason.Outranks(h.l.Reason()):
		want = shared.ErrIllegalTransition
	}
	h.attempt(t, "Suppress", want, func() ([]shared.Event, error) { return h.l.Suppress(reason, propBase) })
	if want == nil && (h.l.State() != StateSuppressed || h.l.Reason() != reason) {
		t.Fatalf("Suppress(%s) left the listing %s/%s", reason, h.l.State(), h.l.Reason())
	}
}

func (h *propHarness) restore(t *rapid.T) {
	sellable := rapid.Bool().Draw(t, "nodeSellable")
	var want error
	switch {
	case h.l.State() != StateSuppressed, h.l.Reason() == ReasonDiscontinued:
		want = shared.ErrIllegalTransition
	case !sellable:
		want = ErrNodeNotSellable
	}
	h.attempt(t, "Restore", want, func() ([]shared.Event, error) { return h.l.Restore(sellable, propBase) })
	if want == nil && (h.l.State() != StateLive || h.l.Reason() != "") {
		t.Fatalf("Restore left the listing %s/%s", h.l.State(), h.l.Reason())
	}
}

func (h *propHarness) reconcile(t *rapid.T) {
	s := propSellability(t)
	before := h.l.Snapshot()
	final := before
	if before.Reason != ReasonDiscontinued {
		final.State, final.Reason = StateLive, ""
		if c := s.Cause(); c != "" {
			final.State, final.Reason = StateSuppressed, c
		}
	}
	changed := final.State != before.State || final.Reason != before.Reason
	events := h.attempt(t, "Reconcile", nil, func() ([]shared.Event, error) { return h.l.Reconcile(s, propBase), nil })
	if (len(events) == 1) != changed || len(events) > 1 {
		t.Fatalf("Reconcile(%+v) from %s/%s raised %d events, state change expected: %v", s, before.State, before.Reason, len(events), changed)
	}
	if h.l.State() != final.State || h.l.Reason() != final.Reason {
		t.Fatalf("Reconcile(%+v) from %s/%s gave %s/%s, want %s/%s", s, before.State, before.Reason, h.l.State(), h.l.Reason(), final.State, final.Reason)
	}
}

// check holds after every step.
func (h *propHarness) check(t *rapid.T) {
	s := h.l.Snapshot()
	checkPropShape(t, s)
	if s.AsOf.Before(h.highWaterAsOf) {
		t.Fatalf("asOf moved backwards: %v < %v", s.AsOf, h.highWaterAsOf)
	}
	h.highWaterAsOf = s.AsOf
	h.everDisc = h.everDisc || s.Reason == ReasonDiscontinued
	if h.everDisc && s.Reason != ReasonDiscontinued {
		t.Fatalf("DISCONTINUED is final, the listing is now %s/%s", s.State, s.Reason)
	}
	if s.Version != 1+h.changes {
		t.Fatalf("version %d, but %d changes were made", s.Version, h.changes)
	}
	back, err := Restore(s)
	if err != nil || back.Snapshot() != s {
		t.Fatalf("Restore(Snapshot()) does not round-trip: %v (%+v vs %+v)", err, s, back)
	}
}

// checkPropShape: the invariants of one snapshot, whatever led to it.
func checkPropShape(t *rapid.T, s Snapshot) {
	if s.Qty < 0 || s.Qty > MaxQty || !s.Basis.Valid() || !s.State.Valid() {
		t.Fatalf("out of range: %+v", s)
	}
	if (s.State == StateLive) != (s.Reason == "") || (s.State == StateSuppressed && !s.Reason.Valid()) {
		t.Fatalf("state/reason mismatch: %s/%s", s.State, s.Reason)
	}
	if s.AsOf.IsZero() != (s.FeedID == "") || (s.AsOf.IsZero() && (s.Qty != 0 || s.Basis != BasisUnknown)) {
		t.Fatalf("a listing without a feed must be 0/UNKNOWN with no asOf/feedId: %+v", s)
	}
}

// TestListingModelProp drives a Listing through random Create + ApplyAvailability / ZeroOut /
// Restock / Suppress / Restore / Reconcile sequences against the model above.
func TestListingModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		owner := rapid.SampledFrom([]OwnerRef{"", "S-1"}).Draw(t, "owner")
		s := propSellability(t)
		l, events, err := CreateOwned("lst-1", "item-1", "node-1", owner, s, propBase)
		if err != nil {
			t.Fatalf("CreateOwned: %v", err)
		}
		wantEvents := 1
		if s.Cause() != "" {
			wantEvents = 2
		}
		if len(events) != wantEvents || (l.State() == StateLive) != (s.Cause() == "") || l.Reason() != s.Cause() || l.Version() != 1 {
			t.Fatalf("CreateOwned(%+v) gave %s/%s v%d with %d events", s, l.State(), l.Reason(), l.Version(), len(events))
		}
		h := &propHarness{l: l}
		t.Repeat(map[string]func(*rapid.T){
			"apply": h.apply, "zero": h.zeroOut, "restock": h.restock,
			"suppress": h.suppress, "restore": h.restore, "reconcile": h.reconcile,
			"": h.check,
		})
	})
}

// TestRestockOrderDoesNotChangeTheTotalProp: a restock is a delta (ADR 0015), so the quantity is
// the sum of the restocks whatever the order they arrive in.
func TestRestockOrderDoesNotChangeTheTotalProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		qtys := rapid.SliceOfN(rapid.IntRange(1, 50), 1, 8).Draw(t, "qtys")
		run := func(order []int) int {
			l, _, err := Create("lst-1", "item-1", "node-1", Sellability{NodeActive: true}, propBase)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			for i, q := range order {
				if _, err := l.Restock(q, propBase.Add(time.Duration(i)*time.Minute), fmt.Sprintf("ret-%d", i), propBase); err != nil {
					t.Fatalf("Restock(%d): %v", q, err)
				}
			}
			return l.Availability().Qty
		}
		rev := make([]int, len(qtys))
		sum := 0
		for i, q := range qtys {
			rev[len(qtys)-1-i] = q
			sum += q
		}
		if a, b := run(qtys), run(rev); a != sum || b != sum {
			t.Fatalf("restocks %v: total %d, reversed %d, want %d", qtys, a, b, sum)
		}
	})
}
