package nodestatus

import (
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared"
)

var nsModelEpoch = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// nsModel is the independent model of one NodeStatusView: the status, its instant at
// microsecond precision and how many changes were saved. It never reads the view back.
type nsModel struct {
	status  Status
	at      time.Time // UTC, microseconds
	version int64
}

// nsView is every getter of the view, compared as one value.
type nsView struct {
	ID       ID
	Status   Status
	StatusAt time.Time
	Version  int64
	Sellable bool
}

func viewOfNS(v *View) nsView {
	return nsView{ID: v.ID(), Status: v.Status(), StatusAt: v.StatusAt(), Version: v.Version(), Sellable: v.Sellable()}
}

type nsHarness struct {
	v   *View
	m   nsModel
	cov *modelCoverage
}

// nsInstant draws an instant around the model's current one, including the boundaries
// that UTC truncation decides: 1ns before is a microsecond earlier, 999ns after is the
// same instant, and a non-UTC zone names the same instant.
func (h *nsHarness) nsInstant(t *rapid.T) time.Time {
	switch rapid.IntRange(0, 6).Draw(t, "when") {
	case 0:
		return time.Time{}
	case 1:
		return h.m.at.Add(-time.Duration(rapid.IntRange(1, 3).Draw(t, "back")) * time.Minute)
	case 2:
		return h.m.at.Add(-time.Nanosecond)
	case 3:
		return h.m.at.Add(999 * time.Nanosecond).In(time.FixedZone("BRT", -3*3600))
	default:
		return h.m.at.Add(time.Duration(rapid.IntRange(1, 3).Draw(t, "ahead")) * time.Minute)
	}
}

// predictObserve is the documented ordering (ADR 0002, A13) on the model alone.
func (m nsModel) predictObserve(status Status, at time.Time) (Outcome, string, error) {
	observable := status == StatusActive || status == StatusSuspended || status == StatusRetired
	switch {
	case !observable || at.IsZero():
		return Ignored, "observe-invalid", shared.ErrValidation
	case m.status == StatusRetired && status != StatusRetired:
		return Ignored, "observe-ignored-retired", nil
	case shared.UTC(at).Before(m.at):
		return Ignored, "observe-ignored-older", nil
	case m.status == status:
		return Repeated, "observe-repeated", nil
	}
	return Changed, "observe-changed", nil
}

func (h *nsHarness) observe(t *rapid.T) {
	status := rapid.SampledFrom([]Status{StatusActive, StatusSuspended, StatusRetired, StatusProposed, "", "active"}).Draw(t, "status")
	if rapid.IntRange(0, 5).Draw(t, "retire") == 0 {
		status = StatusRetired
	}
	at := h.nsInstant(t)
	wantOut, label, wantErr := h.m.predictObserve(status, at)
	h.cov.hit(label)
	before := viewOfNS(h.v)
	got, err := h.v.Observe(status, at)
	if got != wantOut {
		t.Fatalf("Observe(%s, %v) from %s@%v = %v, want %v", status, at, h.m.status, h.m.at, got, wantOut)
	}
	if wantErr != nil || err != nil {
		if !errors.Is(err, wantErr) || wantErr == nil {
			t.Fatalf("Observe(%s, %v): error %v, want %v", status, at, err, wantErr)
		}
		return
	}
	if wantOut == Changed {
		h.m.status, h.m.at = status, shared.UTC(at)
		h.m.version++
	}
	if wantOut != Changed && viewOfNS(h.v) != before {
		t.Fatalf("Observe outcome %v changed the view: %+v -> %+v", wantOut, before, viewOfNS(h.v))
	}
}

// corrupt: Restore refuses every snapshot that breaks one invariant.
func (h *nsHarness) corrupt(t *rapid.T) {
	s := h.v.Snapshot()
	switch rapid.IntRange(0, 4).Draw(t, "break") {
	case 0:
		s.ID = rapid.SampledFrom([]ID{"", "-x", "bad id"}).Draw(t, "id")
	case 1:
		s.Status = rapid.SampledFrom([]Status{"", "active", "GONE"}).Draw(t, "status")
	case 2:
		s.StatusAt = time.Time{}
	default:
		s.Version = rapid.Int64Range(-1, 0).Draw(t, "version")
	}
	if v, err := Restore(s); !errors.Is(err, shared.ErrInvalidSnapshot) || v != nil {
		t.Fatalf("Restore(%+v) = %v, %v; want ErrInvalidSnapshot", s, v, err)
	}
}

func (h *nsHarness) check(t *rapid.T) {
	want := nsView{ID: "node-1", Status: h.m.status, StatusAt: h.m.at, Version: h.m.version, Sellable: h.m.status == StatusActive}
	if got := viewOfNS(h.v); got != want {
		t.Fatalf("view %+v, model %+v", got, want)
	}
	back, err := Restore(h.v.Snapshot())
	if err != nil || viewOfNS(back) != want {
		t.Fatalf("Restore(Snapshot()) = %+v, %v; want %+v", back, err, want)
	}
}

func runNodeStatusModel(t *rapid.T, cov *modelCoverage) {
	status := rapid.SampledFrom([]Status{StatusProposed, StatusActive, StatusSuspended, StatusRetired}).Draw(t, "first")
	first := nsModelEpoch.Add(time.Duration(rapid.IntRange(0, 999).Draw(t, "ns")))
	if v, err := New("node-1", rapid.SampledFrom([]Status{"", "BOGUS"}).Draw(t, "badFirst"), first); !errors.Is(err, shared.ErrValidation) || v != nil {
		t.Fatalf("New with an unknown status = %v, %v", v, err)
	}
	if v, err := New("bad id", status, first); !errors.Is(err, shared.ErrValidation) || v != nil {
		t.Fatalf("New with a bad id = %v, %v", v, err)
	}
	if v, err := New("node-1", status, time.Time{}); !errors.Is(err, shared.ErrValidation) || v != nil {
		t.Fatalf("New with no instant = %v, %v", v, err)
	}
	v, err := New("node-1", status, first)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := &nsHarness{v: v, m: nsModel{status: status, at: first.Truncate(time.Microsecond), version: 1}, cov: cov}
	cov.repeat(t, map[string]func(*rapid.T){"observe": h.observe, "corrupt": h.corrupt}, h.check, func() string { return string(h.m.status) })
}

// TestNodeStatusModelProp drives one NodeStatusView through random observations (legal,
// out of order, repeated, after RETIRED and malformed) against an independent model.
func TestNodeStatusModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runNodeStatusModel(t, nil) })
}

// TestNodeStatusModelPropCoverage: the generator reaches every status and every outcome.
func TestNodeStatusModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runNodeStatusModel(t, cov) })
	cov.require(t, []string{"PROPOSED", "ACTIVE", "SUSPENDED", "RETIRED"},
		"observe-invalid", "observe-ignored-retired", "observe-ignored-older", "observe-repeated", "observe-changed")
}
