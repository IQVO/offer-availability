package listing

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared"
)

// lmEpoch is the start of every model run's clock.
var lmEpoch = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// lmZone is a non-UTC zone: an instant in it must land in UTC (A21).
var lmZone = time.FixedZone("BRT", -3*3600)

// lmModel is the independent model of one Listing: the state enum and reason, the four
// availability fields, the owner and the version. It never reads the aggregate back; the
// documented rules (A4, A8-A10, ADR 0013, ADR 0015) are written against these fields.
type lmModel struct {
	owner   OwnerRef
	state   State
	reason  Reason
	qty     int
	basis   Basis
	asOf    time.Time // UTC, microseconds; zero = never fed
	feedID  string
	version int64
}

// lmView is every getter of the aggregate, compared as one value.
type lmView struct {
	ID      ID
	Item    ItemID
	Node    NodeID
	Owner   OwnerRef
	State   State
	Reason  Reason
	Avail   Availability
	Version int64
}

func viewOfListing(l *Listing) lmView {
	return lmView{ID: l.ID(), Item: l.ItemID(), Node: l.NodeID(), Owner: l.OwnerRef(), State: l.State(), Reason: l.Reason(), Avail: l.Availability(), Version: l.Version()}
}

// view is what the model predicts every getter returns; the identity is the literal the
// run created the listing with.
func (m lmModel) view() lmView {
	return lmView{ID: "lst-1", Item: "item-1", Node: "node-1", Owner: m.owner, State: m.state, Reason: m.reason,
		Avail: Availability{Qty: m.qty, Basis: m.basis, AsOf: m.asOf, FeedID: m.feedID}, Version: m.version}
}

// rank is the documented precedence DISCONTINUED > NODE_NOT_SELLABLE > OWNER_SUSPENDED.
func lmRank(r Reason) int {
	return map[Reason]int{ReasonOwnerSuspended: 1, ReasonNodeNotSellable: 2, ReasonDiscontinued: 3}[r]
}

// lmCause is the highest active cause of s, written from ADR 0013 rule 3.
func lmCause(s Sellability) Reason {
	causes := []struct {
		on bool
		r  Reason
	}{{s.ItemDiscontinued, ReasonDiscontinued}, {!s.NodeActive, ReasonNodeNotSellable}, {s.OwnerSuspended, ReasonOwnerSuspended}}
	for _, c := range causes {
		if c.on {
			return c.r
		}
	}
	return ""
}

type lmHarness struct {
	l   *Listing
	m   lmModel
	now time.Time
	cov *modelCoverage
}

// tick advances the caller's clock and returns it with a sub-microsecond part, sometimes in
// another zone: every event header must carry it in UTC at microsecond precision.
func (h *lmHarness) tick(t *rapid.T) time.Time {
	h.now = h.now.Add(time.Minute)
	at := h.now.Add(time.Duration(rapid.IntRange(0, 999).Draw(t, "nowNs")))
	if rapid.Bool().Draw(t, "nowZone") {
		at = at.In(lmZone)
	}
	return at
}

func (h *lmHarness) header(now time.Time) shared.Header {
	return shared.Header{Version: h.m.version, At: now.UTC().Truncate(time.Microsecond)}
}

// instant draws an asOf around the model's current one, with the boundaries UTC truncation
// decides (1ns before is a microsecond earlier; 999ns after is the same instant).
func (h *lmHarness) instant(t *rapid.T, label string) time.Time {
	base := h.m.asOf
	if base.IsZero() {
		base = lmEpoch
	}
	switch rapid.IntRange(0, 7).Draw(t, label) {
	case 0:
		return time.Time{}
	case 1:
		return base.Add(-time.Duration(rapid.IntRange(1, 5).Draw(t, label+"Back")) * time.Minute)
	case 2:
		return base.Add(-time.Nanosecond)
	case 3:
		return base.Add(999 * time.Nanosecond).In(lmZone)
	default:
		return base.Add(time.Duration(rapid.IntRange(1, 5).Draw(t, label+"Ahead"))*time.Minute + time.Duration(rapid.IntRange(0, 999).Draw(t, label+"Ns")))
	}
}

func lmQty(t *rapid.T, label string) int {
	return rapid.OneOf(rapid.IntRange(-2, 30), rapid.IntRange(MaxQty-2, MaxQty+2)).Draw(t, label)
}

func lmRef(t *rapid.T, label string) string {
	return rapid.SampledFrom([]string{"feed-1", "feed-2", "ret-9", "feed-1", "", "bad id"}).Draw(t, label)
}

// expect checks one command against the model. A refusal must be the predicted error and
// leave every getter and the events untouched; otherwise apply updates the model and the
// events must be exactly the ones the model builds (nil for a no-op).
func (h *lmHarness) expect(t *rapid.T, label string, got []shared.Event, err, want error, apply func() []shared.Event) {
	h.cov.hit(label)
	before := viewOfListing(h.l)
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s: error %v, want %v", label, err, want)
	case want != nil:
		if viewOfListing(h.l) != before || len(got) != 0 {
			t.Fatalf("%s: a refused command changed the listing or raised %d events", label, len(got))
		}
	case err != nil:
		t.Fatalf("%s: unexpected error %v", label, err)
	default:
		if wantEvents := apply(); !reflect.DeepEqual(got, wantEvents) {
			t.Fatalf("%s: events\n got %+v\nwant %+v", label, got, wantEvents)
		}
	}
}

func (h *lmHarness) availabilityChanged(now time.Time) []shared.Event {
	return []shared.Event{ListingAvailabilityChanged{
		Header: h.header(now), ListingID: "lst-1", CatalogItemID: "item-1", NodeID: "node-1", OwnerRef: h.m.owner,
		AvailableQty: h.m.qty, Basis: h.m.basis, AsOf: h.m.asOf, FeedID: h.m.feedID,
	}}
}

// predictApply is the documented check order of ApplyAvailability (A9).
func (m lmModel) predictApply(qty int, basis Basis, asOf time.Time, feedID string) (string, error) {
	switch {
	case !basis.Valid() || asOf.IsZero() || !shared.ValidID(feedID):
		return "apply-invalid", shared.ErrValidation
	case qty > MaxQty:
		return "apply-above-max", shared.ErrValidation
	case qty < 0:
		return "apply-negative", ErrNegativeAvailability
	case !m.asOf.IsZero() && !asOf.UTC().Truncate(time.Microsecond).After(m.asOf):
		return "apply-stale", ErrStaleAvailability
	}
	return "apply-ok", nil
}

func (h *lmHarness) setAvailability(qty int, basis Basis, asOf time.Time, feedID string) {
	h.m.qty, h.m.basis, h.m.asOf, h.m.feedID = qty, basis, asOf.UTC().Truncate(time.Microsecond), feedID
	h.m.version++
}

func (h *lmHarness) apply(t *rapid.T) {
	qty := lmQty(t, "qty")
	basis := rapid.SampledFrom([]Basis{BasisPhysical, BasisThroughputConstrained, BasisUnknown, BasisPhysical, "", "physical"}).Draw(t, "basis")
	asOf, feedID, now := h.instant(t, "asOf"), lmRef(t, "feed"), h.tick(t)
	label, want := h.m.predictApply(qty, basis, asOf, feedID)
	events, err := h.l.ApplyAvailability(qty, basis, asOf, feedID, now)
	h.expect(t, label, events, err, want, func() []shared.Event {
		h.setAvailability(qty, basis, asOf, feedID)
		return h.availabilityChanged(now)
	})
}

func (h *lmHarness) zeroOut(t *rapid.T) {
	asOf, feedID, now := h.instant(t, "asOf"), lmRef(t, "feed"), h.tick(t)
	label, want := "zero-noop", error(nil)
	if h.m.qty != 0 {
		label, want = h.m.predictApply(0, h.m.basis, asOf, feedID)
		label = "zero-" + label
	}
	events, err := h.l.ZeroOut(asOf, feedID, now)
	h.expect(t, label, events, err, want, func() []shared.Event {
		if h.m.qty == 0 {
			return nil
		}
		h.setAvailability(0, h.m.basis, asOf, feedID)
		return h.availabilityChanged(now)
	})
}

// predictRestock is ADR 0015's check order: qty > 0 and a valid pair, then the ceiling.
func (m lmModel) predictRestock(qty int, at time.Time, ref string) (string, error) {
	switch {
	case qty <= 0 || at.IsZero() || !shared.ValidID(ref):
		return "restock-invalid", shared.ErrValidation
	case int64(m.qty)+int64(qty) > MaxQty:
		return "restock-above-max", shared.ErrValidation
	case m.asOf.IsZero() || at.UTC().Truncate(time.Microsecond).After(m.asOf):
		return "restock-newer", nil
	}
	return "restock-older", nil
}

func (h *lmHarness) restock(t *rapid.T) {
	qty := rapid.OneOf(rapid.IntRange(-1, 30), rapid.IntRange(MaxQty-2, MaxQty)).Draw(t, "qty")
	at, ref, now := h.instant(t, "at"), lmRef(t, "ref"), h.tick(t)
	label, want := h.m.predictRestock(qty, at, ref)
	events, err := h.l.Restock(qty, at, ref, now)
	h.expect(t, label, events, err, want, func() []shared.Event {
		h.m.qty += qty
		if label == "restock-newer" {
			h.m.asOf, h.m.feedID = at.UTC().Truncate(time.Microsecond), ref
		}
		h.m.version++
		return h.availabilityChanged(now)
	})
}

func (h *lmHarness) suppressed(now time.Time, reason Reason) []shared.Event {
	h.m.state, h.m.reason = StateSuppressed, reason
	h.m.version++
	return []shared.Event{ListingSuppressed{Header: h.header(now), ListingID: "lst-1", NodeID: "node-1", Reason: reason}}
}

func (h *lmHarness) restored(now time.Time) []shared.Event {
	h.m.state, h.m.reason = StateLive, ""
	h.m.version++
	return []shared.Event{ListingRestored{Header: h.header(now), ListingID: "lst-1", NodeID: "node-1"}}
}

func (h *lmHarness) suppress(t *rapid.T) {
	reason := rapid.SampledFrom([]Reason{ReasonOwnerSuspended, ReasonNodeNotSellable, ReasonOwnerSuspended, ReasonNodeNotSellable, ReasonDiscontinued, "", "discontinued"}).Draw(t, "reason")
	now := h.tick(t)
	label, want := "suppress-live", error(nil)
	switch {
	case lmRank(reason) == 0:
		label, want = "suppress-invalid", shared.ErrValidation
	case h.m.state == StateSuppressed && lmRank(reason) <= lmRank(h.m.reason):
		label, want = "suppress-illegal", shared.ErrIllegalTransition
	case h.m.state == StateSuppressed:
		label = "suppress-outranks"
	}
	events, err := h.l.Suppress(reason, now)
	h.expect(t, label, events, err, want, func() []shared.Event { return h.suppressed(now, reason) })
}

func (h *lmHarness) restore(t *rapid.T) {
	sellable, now := rapid.Bool().Draw(t, "nodeSellable"), h.tick(t)
	label, want := "restore-ok", error(nil)
	switch {
	case h.m.state != StateSuppressed:
		label, want = "restore-live", shared.ErrIllegalTransition
	case h.m.reason == ReasonDiscontinued:
		label, want = "restore-final", shared.ErrIllegalTransition
	case !sellable:
		label, want = "restore-node", ErrNodeNotSellable
	}
	events, err := h.l.Restore(sellable, now)
	h.expect(t, label, events, err, want, func() []shared.Event { return h.restored(now) })
}

func drawSellability(t *rapid.T) Sellability {
	return Sellability{
		NodeActive:       rapid.IntRange(0, 2).Draw(t, "nodeActive") > 0,
		ItemDiscontinued: rapid.IntRange(0, 5).Draw(t, "itemDiscontinued") == 0,
		OwnerSuspended:   rapid.Bool().Draw(t, "ownerSuspended"),
	}
}

func (h *lmHarness) reconcile(t *rapid.T) {
	s, now := drawSellability(t), h.tick(t)
	cause := lmCause(s)
	label := "reconcile-noop"
	switch {
	case h.m.reason == ReasonDiscontinued:
		label = "reconcile-final"
	case cause == "" && h.m.state == StateSuppressed:
		label = "reconcile-restored"
	case cause != "" && cause != h.m.reason:
		label = "reconcile-suppressed"
	}
	events := h.l.Reconcile(s, now)
	h.expect(t, label, events, nil, nil, func() []shared.Event {
		switch label {
		case "reconcile-restored":
			return h.restored(now)
		case "reconcile-suppressed":
			return h.suppressed(now, cause)
		}
		return nil
	})
}

// lmBreaks each break one Restore invariant of a valid snapshot.
var lmBreaks = []func(s *Snapshot){
	func(s *Snapshot) { s.ID = "" },
	func(s *Snapshot) { s.ItemID = "bad id" },
	func(s *Snapshot) { s.NodeID = "-n" },
	func(s *Snapshot) { s.OwnerRef = "bad owner" },
	func(s *Snapshot) { s.State = "GONE" },
	func(s *Snapshot) { s.State, s.Reason = StateLive, ReasonOwnerSuspended },
	func(s *Snapshot) { s.State, s.Reason = StateSuppressed, "" },
	func(s *Snapshot) { s.State, s.Reason = StateSuppressed, "BOGUS" },
	func(s *Snapshot) { s.Qty = -1 },
	func(s *Snapshot) { s.Qty, s.AsOf, s.FeedID = MaxQty+1, lmEpoch, "feed-1" },
	func(s *Snapshot) { s.Basis = "" },
	func(s *Snapshot) { s.AsOf, s.FeedID = time.Time{}, "feed-1" },
	func(s *Snapshot) { s.AsOf, s.FeedID = lmEpoch, "" },
	func(s *Snapshot) { s.AsOf, s.FeedID = lmEpoch, "bad id" },
	func(s *Snapshot) { s.AsOf, s.FeedID, s.Qty, s.Basis = time.Time{}, "", 1, BasisUnknown },
	func(s *Snapshot) { s.AsOf, s.FeedID, s.Qty, s.Basis = time.Time{}, "", 0, BasisPhysical },
	func(s *Snapshot) { s.Version = 0 },
}

// corrupt: Restore refuses a snapshot that breaks exactly one invariant.
func (h *lmHarness) corrupt(t *rapid.T) {
	i := rapid.IntRange(0, len(lmBreaks)-1).Draw(t, "break")
	s := h.l.Snapshot()
	lmBreaks[i](&s)
	if l, err := Restore(s); !errors.Is(err, shared.ErrInvalidSnapshot) || l != nil {
		t.Fatalf("break %d: Restore(%+v) = %v, %v; want ErrInvalidSnapshot", i, s, l, err)
	}
	h.cov.hit("corrupt")
}

func (h *lmHarness) check(t *rapid.T) {
	want := h.m.view()
	if got := viewOfListing(h.l); got != want {
		t.Fatalf("listing\n got %+v\nwant %+v", got, want)
	}
	back, err := Restore(h.l.Snapshot())
	if err != nil || viewOfListing(back) != want {
		t.Fatalf("Restore(Snapshot()) = %v: %+v, want %+v", err, back, want)
	}
}

func (h *lmHarness) state() string {
	if h.m.state == StateLive {
		return string(StateLive)
	}
	return string(h.m.reason)
}

// lmCreated is what Create must raise for s, built from the model.
func lmCreated(owner OwnerRef, s Sellability, now time.Time) []shared.Event {
	at := now.UTC().Truncate(time.Microsecond)
	events := []shared.Event{ListingCreated{Header: shared.Header{Version: 1, At: at}, ListingID: "lst-1", CatalogItemID: "item-1", NodeID: "node-1", OwnerRef: owner}}
	if c := lmCause(s); c != "" {
		events = append(events, ListingSuppressed{Header: shared.Header{Version: 1, At: at}, ListingID: "lst-1", NodeID: "node-1", Reason: c})
	}
	return events
}

func lmCreateRefusals(t *rapid.T, s Sellability) {
	bad := []struct {
		id    ID
		item  ItemID
		node  NodeID
		owner OwnerRef
	}{{"", "item-1", "node-1", ""}, {"lst-1", "bad id", "node-1", ""}, {"lst-1", "item-1", "-n", ""}, {"lst-1", "item-1", "node-1", "bad owner"}}
	b := bad[rapid.IntRange(0, len(bad)-1).Draw(t, "badCreate")]
	if l, events, err := CreateOwned(b.id, b.item, b.node, b.owner, s, lmEpoch); !errors.Is(err, shared.ErrValidation) || l != nil || events != nil {
		t.Fatalf("CreateOwned(%+v) = %v, %v, %v; want ErrValidation", b, l, events, err)
	}
}

func runListingModel(t *rapid.T, cov *modelCoverage) {
	owner := rapid.SampledFrom([]OwnerRef{"", "S-1"}).Draw(t, "owner")
	s := drawSellability(t)
	lmCreateRefusals(t, s)
	h := &lmHarness{now: lmEpoch, cov: cov}
	now := h.tick(t)
	l, events, err := CreateOwned("lst-1", "item-1", "node-1", owner, s, now)
	if err != nil {
		t.Fatalf("CreateOwned: %v", err)
	}
	if want := lmCreated(owner, s, now); !reflect.DeepEqual(events, want) {
		t.Fatalf("CreateOwned(%+v) events\n got %+v\nwant %+v", s, events, want)
	}
	h.l, h.m = l, lmModel{owner: owner, state: StateLive, basis: BasisUnknown, version: 1}
	if c := lmCause(s); c != "" {
		h.m.state, h.m.reason = StateSuppressed, c
	}
	cov.repeat(t, map[string]func(*rapid.T){
		"apply": h.apply, "zero": h.zeroOut, "restock": h.restock,
		"suppress": h.suppress, "restore": h.restore, "reconcile": h.reconcile, "corrupt": h.corrupt,
	}, h.check, h.state)
}

// TestListingModelProp drives a Listing through random Create + ApplyAvailability / ZeroOut /
// Restock / Suppress / Restore / Reconcile sequences, legal and illegal, against an
// independent model: every return value, error and event is predicted, a refused command
// changes nothing, and every step round-trips through Snapshot/Restore.
func TestListingModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runListingModel(t, nil) })
}

// TestListingModelPropCoverage: the generator reaches every state and reason and every
// outcome of every command.
func TestListingModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runListingModel(t, cov) })
	cov.require(t, []string{"LIVE", string(ReasonOwnerSuspended), string(ReasonNodeNotSellable), string(ReasonDiscontinued)},
		"apply-ok", "apply-invalid", "apply-above-max", "apply-negative", "apply-stale",
		"zero-noop", "zero-apply-ok", "zero-apply-stale", "zero-apply-invalid",
		"restock-invalid", "restock-above-max", "restock-newer", "restock-older",
		"suppress-live", "suppress-invalid", "suppress-illegal", "suppress-outranks",
		"restore-ok", "restore-live", "restore-final", "restore-node",
		"reconcile-noop", "reconcile-final", "reconcile-restored", "reconcile-suppressed", "corrupt")
}

// TestRestockOrderDoesNotChangeTheTotalProp: a restock is a delta (ADR 0015), so the quantity is
// the sum of the restocks whatever the order they arrive in.
func TestRestockOrderDoesNotChangeTheTotalProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		qtys := rapid.SliceOfN(rapid.IntRange(1, 50), 1, 8).Draw(t, "qtys")
		run := func(order []int) int {
			l, _, err := Create("lst-1", "item-1", "node-1", Sellability{NodeActive: true}, lmEpoch)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			for i, q := range order {
				if _, err := l.Restock(q, lmEpoch.Add(time.Duration(i)*time.Minute), fmt.Sprintf("ret-%d", i), lmEpoch); err != nil {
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
