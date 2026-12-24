package catalog

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared"
	"github.com/claudioed/offer-availability/internal/domain/shared/gs1"
)

var cmEpoch = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// cmLevels is the documented order of the pack levels, lowest first (ADR 0006).
var cmLevels = []PackLevel{PackLevelEach, PackLevelInner, PackLevelCase, PackLevelPallet}

func cmRank(l PackLevel) int {
	for i, x := range cmLevels {
		if x == l {
			return i + 1
		}
	}
	return 0
}

// cmPool is the GTINs a run draws from: a small pool, so declarations collide with held
// GTINs (redeclare, already assigned) as often as they are new.
var cmPool = func() []gs1.GTIN {
	out := make([]gs1.GTIN, 6)
	for i := range out {
		g, err := gs1.NewGTIN(fmt.Sprintf("030410900%04d", i+1))
		if err != nil {
			panic(err)
		}
		out[i] = g
	}
	return out
}()

// cmModel is the independent model of one catalogue item: the state enum, the version and
// the pack levels in declaration order (retired ones kept). It never reads the aggregate.
type cmModel struct {
	spec    Spec
	state   State
	version int64
	defs    []PackLevelDef
}

func (m cmModel) byGTIN(g gs1.GTIN) int {
	for i, d := range m.defs {
		if d.GTIN == g {
			return i
		}
	}
	return -1
}

func (m cmModel) active(l PackLevel) int {
	for i, d := range m.defs {
		if d.Level == l && d.Active {
			return i
		}
	}
	return -1
}

func (m cmModel) declared(l PackLevel) bool {
	for _, d := range m.defs {
		if d.Level == l {
			return true
		}
	}
	return false
}

// sorted is the documented Packaging() order: lowest level first, declaration order within.
func (m cmModel) sorted() []PackLevelDef {
	var out []PackLevelDef
	for _, l := range cmLevels {
		for _, d := range m.defs {
			if d.Level == l {
				out = append(out, d)
			}
		}
	}
	return out
}

type cmHarness struct {
	it  *Item
	m   cmModel
	now time.Time
	cov *modelCoverage
}

func (h *cmHarness) tick(t *rapid.T) time.Time {
	h.now = h.now.Add(time.Minute)
	return h.now.Add(time.Duration(rapid.IntRange(0, 999).Draw(t, "nowNs")))
}

func cmAt(now time.Time) time.Time { return now.UTC().Truncate(time.Microsecond) }

// expect checks one command against the model: a refusal must be the predicted error and
// change nothing (getters, pack levels, no events); otherwise the events are exactly the ones
// apply builds from the model.
func (h *cmHarness) expect(t *rapid.T, label string, got []shared.Event, err, want error, apply func() []shared.Event) {
	h.cov.hit(label)
	snap, defs := h.it.Snapshot(), h.it.PackLevels()
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s: error %v, want %v", label, err, want)
	case want != nil:
		if h.it.Snapshot() != snap || !reflect.DeepEqual(h.it.PackLevels(), defs) || len(got) != 0 {
			t.Fatalf("%s: a refused command changed the item or raised %d events", label, len(got))
		}
	case err != nil:
		t.Fatalf("%s: unexpected error %v", label, err)
	default:
		if wantEvents := apply(); !reflect.DeepEqual(got, wantEvents) {
			t.Fatalf("%s: events\n got %+v\nwant %+v", label, got, wantEvents)
		}
	}
}

func (h *cmHarness) discontinue(t *rapid.T) {
	if rapid.IntRange(0, 7).Draw(t, "discontinueNow") != 0 {
		return // weight: a DISCONTINUED item takes no more packaging, so discontinue rarely
	}
	now := h.tick(t)
	label := "discontinue-ok"
	if h.m.state == StateDiscontinued {
		label = "discontinue-noop"
	}
	events := h.it.Discontinue(now)
	h.expect(t, label, events, nil, nil, func() []shared.Event {
		if label == "discontinue-noop" {
			return nil
		}
		h.m.state = StateDiscontinued
		h.m.version++
		return []shared.Event{CatalogItemDiscontinued{Header: shared.Header{Version: h.m.version, At: cmAt(now)}, CatalogItemID: "item-1"}}
	})
}

func (h *cmHarness) retire(t *rapid.T) {
	l := rapid.SampledFrom(append([]PackLevel{"", "each"}, cmLevels...)).Draw(t, "level")
	now := h.tick(t)
	n := h.m.active(l)
	var label string
	var want error
	switch {
	case cmRank(l) == 0:
		label, want = "retire-invalid", ErrInvalidPackLevel
	case n >= 0:
		label = "retire-ok"
	case h.m.declared(l):
		label = "retire-history"
	default:
		label, want = "retire-notfound", ErrPackLevelNotFound
	}
	events, err := h.it.RetirePackLevel(l, now)
	h.expect(t, label, events, err, want, func() []shared.Event {
		if n < 0 {
			return nil
		}
		h.m.version++
		return []shared.Event{h.retireDef(n, now)}
	})
}

func (h *cmHarness) retireDef(n int, now time.Time) shared.Event {
	h.m.defs[n].Active, h.m.defs[n].RetiredAt = false, cmAt(now)
	d := h.m.defs[n]
	return CatalogItemPackLevelRetired{Header: shared.Header{Version: h.m.version, At: cmAt(now)}, CatalogItemID: "item-1", Level: d.Level, GTIN: d.GTIN, RetiredAt: cmAt(now)}
}

func (h *cmHarness) check(t *rapid.T) {
	m := h.m
	wantSnap := Snapshot{ID: "item-1", Title: m.spec.Title, LengthMm: m.spec.LengthMm, WidthMm: m.spec.WidthMm, HeightMm: m.spec.HeightMm,
		WeightG: m.spec.WeightG, Hazmat: m.spec.Hazmat, Fragile: m.spec.Fragile, State: m.state, Version: m.version, GTIN: m.spec.GTIN}
	if got := h.it.Snapshot(); got != wantSnap {
		t.Fatalf("snapshot\n got %+v\nwant %+v", got, wantSnap)
	}
	if h.it.ID() != "item-1" || h.it.Spec() != m.spec || h.it.State() != m.state || h.it.Version() != m.version ||
		h.it.Discontinued() != (m.state == StateDiscontinued) || h.it.GTIN() != m.spec.GTIN {
		t.Fatalf("getters disagree with the model %+v", m)
	}
	if !reflect.DeepEqual(h.it.PackLevels(), m.defs) || !reflect.DeepEqual(h.it.Packaging(), m.sorted()) {
		t.Fatalf("pack levels\n got %+v\nwant %+v", h.it.PackLevels(), m.defs)
	}
	back, err := RestorePackaged(h.it.Snapshot(), h.it.PackLevels())
	if err != nil || back.Snapshot() != wantSnap || back.Spec() != m.spec || !reflect.DeepEqual(back.PackLevels(), m.defs) {
		t.Fatalf("RestorePackaged(Snapshot(), PackLevels()) = %v: %+v / %+v", err, back, m)
	}
}

func (h *cmHarness) state() string {
	if h.m.state == StateDiscontinued {
		return string(StateDiscontinued)
	}
	top := "NONE"
	for _, l := range cmLevels {
		if h.m.active(l) >= 0 {
			top = string(l)
		}
	}
	return "ACTIVE/" + top
}

func runCatalogModel(t *rapid.T, cov *modelCoverage) {
	spec := Spec{Title: "Bottle", LengthMm: 270, WidthMm: 75, HeightMm: 75, WeightG: 340, Fragile: rapid.Bool().Draw(t, "fragile")}
	if rapid.Bool().Draw(t, "ownGTIN") {
		spec.GTIN = cmPool[0]
	}
	h := &cmHarness{now: cmEpoch, cov: cov}
	now := h.tick(t)
	it, events, err := Create("item-1", spec, now)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := []shared.Event{CatalogItemCreated{Header: shared.Header{Version: 1, At: cmAt(now)}, CatalogItemID: "item-1", Title: spec.Title,
		LengthMm: spec.LengthMm, WidthMm: spec.WidthMm, HeightMm: spec.HeightMm, WeightG: spec.WeightG, Hazmat: spec.Hazmat, Fragile: spec.Fragile, GTIN: spec.GTIN}}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("Create events\n got %+v\nwant %+v", events, want)
	}
	h.it, h.m = it, cmModel{spec: spec, state: StateActive, version: 1}
	cov.repeat(t, map[string]func(*rapid.T){
		"declare": h.declare, "declareChain": h.declare, "redeclare": h.redeclareHeld, "retire": h.retire,
		"discontinue": h.discontinue, "corrupt": h.corrupt,
	}, h.check, h.state)
}

// TestCatalogItemModelProp drives one catalogue item through random DeclarePackLevel /
// RetirePackLevel / Discontinue sequences (new GTINs, supersessions, in-place redeclarations,
// held GTINs at the wrong level, broken chains, bad shapes, a DISCONTINUED item) against an
// independent model of ADR 0006 and A3: every error, event, getter and the
// RestorePackaged(Snapshot(), PackLevels()) round trip is checked after every step.
func TestCatalogItemModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runCatalogModel(t, nil) })
}

// TestCatalogItemModelPropCoverage: the generator builds the whole chain up to PALLET, and
// every command reaches every outcome.
func TestCatalogItemModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runCatalogModel(t, cov) })
	cov.require(t, []string{"ACTIVE/NONE", "ACTIVE/EACH", "ACTIVE/INNER", "ACTIVE/CASE", "ACTIVE/PALLET", string(StateDiscontinued)},
		"declare-new", "declare-supersede", "declare-dims", "declare-identical", "declare-shape-level", "declare-shape-gtin",
		"declare-shape-units", "declare-shape-each", "declare-shape-min2", "declare-shape-child", "declare-shape-dims",
		"declare-discontinued", "declare-assigned", "declare-immutable", "declare-chain-order", "declare-chain-units",
		"declare-chain-weight", "retire-ok", "retire-history", "retire-notfound", "retire-invalid",
		"discontinue-ok", "discontinue-noop", "corrupt")
}
