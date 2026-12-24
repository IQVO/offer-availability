package sellerstatus

import (
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared"
)

var ssModelEpoch = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// ssModel is the independent model of one SellerStatusView: the status, its asOf at
// microsecond precision and how many changes were saved. It never reads the view back.
type ssModel struct {
	status  Status
	asOf    time.Time // UTC, microseconds
	version int64
}

// ssView is every getter of the view, compared as one value.
type ssView struct {
	ID        ID
	Status    Status
	AsOf      time.Time
	Version   int64
	Suspended bool
}

func viewOfSS(v *View) ssView {
	return ssView{ID: v.ID(), Status: v.Status(), AsOf: v.AsOf(), Version: v.Version(), Suspended: v.Suspended()}
}

type ssHarness struct {
	v   *View
	m   ssModel
	cov *modelCoverage
}

// ssInstant draws an instant around the model's current one, including the boundaries
// UTC truncation decides: 1ns before is a microsecond earlier, 999ns after (in another
// zone) is the same instant.
func (h *ssHarness) ssInstant(t *rapid.T) time.Time {
	switch rapid.IntRange(0, 6).Draw(t, "when") {
	case 0:
		return time.Time{}
	case 1:
		return h.m.asOf.Add(-time.Duration(rapid.IntRange(1, 3).Draw(t, "back")) * time.Minute)
	case 2:
		return h.m.asOf.Add(-time.Nanosecond)
	case 3:
		return h.m.asOf.Add(999 * time.Nanosecond).In(time.FixedZone("BRT", -3*3600))
	default:
		return h.m.asOf.Add(time.Duration(rapid.IntRange(1, 3).Draw(t, "ahead")) * time.Minute)
	}
}

// predictObserve is the documented ordering (ADR 0013, rule 2) on the model alone.
func (m ssModel) predictObserve(status Status, asOf time.Time) (Outcome, string, error) {
	switch {
	case (status != StatusActive && status != StatusSuspended) || asOf.IsZero():
		return Ignored, "observe-invalid", shared.ErrValidation
	case shared.UTC(asOf).Before(m.asOf):
		return Ignored, "observe-ignored", nil
	case m.status == status:
		return Repeated, "observe-repeated", nil
	}
	return Changed, "observe-changed", nil
}

func (h *ssHarness) observe(t *rapid.T) {
	status := rapid.SampledFrom([]Status{StatusActive, StatusSuspended, StatusActive, StatusSuspended, "", "suspended", "CLOSED"}).Draw(t, "status")
	asOf := h.ssInstant(t)
	wantOut, label, wantErr := h.m.predictObserve(status, asOf)
	h.cov.hit(label)
	before := viewOfSS(h.v)
	got, err := h.v.Observe(status, asOf)
	if got != wantOut {
		t.Fatalf("Observe(%s, %v) from %s@%v = %v, want %v", status, asOf, h.m.status, h.m.asOf, got, wantOut)
	}
	if wantErr != nil || err != nil {
		if !errors.Is(err, wantErr) || wantErr == nil {
			t.Fatalf("Observe(%s, %v): error %v, want %v", status, asOf, err, wantErr)
		}
		return
	}
	if wantOut == Changed {
		h.m.status, h.m.asOf = status, shared.UTC(asOf)
		h.m.version++
	}
	if wantOut != Changed && viewOfSS(h.v) != before {
		t.Fatalf("Observe outcome %v changed the view: %+v -> %+v", wantOut, before, viewOfSS(h.v))
	}
}

// corrupt: Restore refuses every snapshot that breaks one invariant.
func (h *ssHarness) corrupt(t *rapid.T) {
	s := h.v.Snapshot()
	switch rapid.IntRange(0, 3).Draw(t, "break") {
	case 0:
		s.ID = rapid.SampledFrom([]ID{"", "-x", "bad id"}).Draw(t, "id")
	case 1:
		s.Status = rapid.SampledFrom([]Status{"", "active", "CLOSED"}).Draw(t, "status")
	case 2:
		s.AsOf = time.Time{}
	default:
		s.Version = rapid.Int64Range(-1, 0).Draw(t, "version")
	}
	if v, err := Restore(s); !errors.Is(err, shared.ErrInvalidSnapshot) || v != nil {
		t.Fatalf("Restore(%+v) = %v, %v; want ErrInvalidSnapshot", s, v, err)
	}
}

func (h *ssHarness) check(t *rapid.T) {
	want := ssView{ID: "S-1", Status: h.m.status, AsOf: h.m.asOf, Version: h.m.version, Suspended: h.m.status == StatusSuspended}
	if got := viewOfSS(h.v); got != want {
		t.Fatalf("view %+v, model %+v", got, want)
	}
	back, err := Restore(h.v.Snapshot())
	if err != nil || viewOfSS(back) != want {
		t.Fatalf("Restore(Snapshot()) = %+v, %v; want %+v", back, err, want)
	}
}

func runSellerStatusModel(t *rapid.T, cov *modelCoverage) {
	status := rapid.SampledFrom([]Status{StatusActive, StatusSuspended}).Draw(t, "first")
	first := ssModelEpoch.Add(time.Duration(rapid.IntRange(0, 999).Draw(t, "ns")))
	if v, err := New("S-1", rapid.SampledFrom([]Status{"", "CLOSED"}).Draw(t, "badFirst"), first); !errors.Is(err, shared.ErrValidation) || v != nil {
		t.Fatalf("New with an unknown status = %v, %v", v, err)
	}
	if v, err := New("bad id", status, first); !errors.Is(err, shared.ErrValidation) || v != nil {
		t.Fatalf("New with a bad id = %v, %v", v, err)
	}
	if v, err := New("S-1", status, time.Time{}); !errors.Is(err, shared.ErrValidation) || v != nil {
		t.Fatalf("New with no instant = %v, %v", v, err)
	}
	v, err := New("S-1", status, first)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := &ssHarness{v: v, m: ssModel{status: status, asOf: first.Truncate(time.Microsecond), version: 1}, cov: cov}
	cov.repeat(t, map[string]func(*rapid.T){"observe": h.observe, "corrupt": h.corrupt}, h.check, func() string { return string(h.m.status) })
}

// TestSellerStatusModelProp drives one SellerStatusView through random observations
// (newer, older, same instant, repeated and malformed) against an independent model.
func TestSellerStatusModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runSellerStatusModel(t, nil) })
}

// TestSellerStatusModelPropCoverage: the generator reaches both statuses and every outcome.
func TestSellerStatusModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runSellerStatusModel(t, cov) })
	cov.require(t, []string{"ACTIVE", "SUSPENDED"},
		"observe-invalid", "observe-ignored", "observe-repeated", "observe-changed")
}
