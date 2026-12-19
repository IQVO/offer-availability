package catalog

import (
	"errors"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared"
	"github.com/claudioed/offer-availability/internal/domain/shared/gs1"
)

// The DeclarePackLevel half of the catalogue model (catalog_model_prop_test.go): generators
// biased toward a valid chain, and the documented check order of ADR 0006 on the model.

// cmShape predicts checkPackShape: the level, the GTIN, unitsPerPack, the EACH and child
// rules, then the dimensions and the weight.
func cmShape(l PackLevel, s PackSpec) (string, error) {
	switch {
	case cmRank(l) == 0:
		return "declare-shape-level", ErrInvalidPackLevel
	case s.GTIN.IsZero():
		return "declare-shape-gtin", ErrInvalidGTIN
	case s.UnitsPerPack < 1 || s.UnitsPerPack > MaxPackQuantity:
		return "declare-shape-units", ErrInvalidPackQuantity
	case l == PackLevelEach && (s.UnitsPerPack != 1 || !s.ChildGTIN.IsZero()):
		return "declare-shape-each", ErrInvalidPackQuantity
	case l != PackLevelEach && s.UnitsPerPack < 2:
		return "declare-shape-min2", ErrInvalidPackQuantity
	case l != PackLevelEach && s.ChildGTIN.IsZero():
		return "declare-shape-child", ErrPackLevelOrder
	case !cmDimsOK(s):
		return "declare-shape-dims", ErrInvalidPackDimensions
	}
	return "", nil
}

// cmDimsOK: each dimension and the weight in 0..MaxDimension, and the three dimensions all
// set or all absent.
func cmDimsOK(s PackSpec) bool {
	set := 0
	for _, d := range []int{s.LengthMm, s.WidthMm, s.HeightMm, s.GrossWeightG} {
		if d < 0 || d > MaxDimension {
			return false
		}
	}
	for _, d := range []int{s.LengthMm, s.WidthMm, s.HeightMm} {
		if d != 0 {
			set++
		}
	}
	return set == 0 || set == 3
}

// chain predicts checkChain: the child is an active, lower level of this item, unitsPerPack
// is at least two of the child's, and a stated weight covers the contents.
func (m cmModel) chain(l PackLevel, s PackSpec) (string, error) {
	if l == PackLevelEach {
		return "", nil
	}
	c := m.byGTIN(s.ChildGTIN)
	if c < 0 || !m.defs[c].Active || cmRank(m.defs[c].Level) >= cmRank(l) {
		return "declare-chain-order", ErrPackLevelOrder
	}
	child := m.defs[c]
	if s.UnitsPerPack%child.UnitsPerPack != 0 || s.UnitsPerPack < 2*child.UnitsPerPack {
		return "declare-chain-units", ErrInvalidPackQuantity
	}
	if s.GrossWeightG > 0 && int64(s.GrossWeightG) < int64(s.UnitsPerPack/child.UnitsPerPack)*int64(child.GrossWeightG) {
		return "declare-chain-weight", ErrInvalidPackDimensions
	}
	return "", nil
}

// predictHeld is the rule for a GTIN this item already holds.
func (m cmModel) predictHeld(n int, l PackLevel, s PackSpec) (string, error) {
	cur := m.defs[n]
	switch {
	case cur.Level != l || !cur.Active:
		return "declare-assigned", ErrGtinAlreadyAssigned
	case cur.ChildGTIN != s.ChildGTIN || cur.UnitsPerPack != s.UnitsPerPack:
		return "declare-immutable", ErrPackQuantityImmutable
	case cur.LengthMm == s.LengthMm && cur.WidthMm == s.WidthMm && cur.HeightMm == s.HeightMm && cur.GrossWeightG == s.GrossWeightG:
		return "declare-identical", nil
	}
	if label, err := m.chain(l, s); err != nil && !errors.Is(err, ErrPackLevelOrder) {
		return label, err
	}
	return "declare-dims", nil
}

// predictDeclare is the whole documented check order of DeclarePackLevel.
func (m cmModel) predictDeclare(l PackLevel, s PackSpec) (string, error) {
	if label, err := cmShape(l, s); err != nil {
		return label, err
	}
	if m.state == StateDiscontinued {
		return "declare-discontinued", shared.ErrIllegalTransition
	}
	if n := m.byGTIN(s.GTIN); n >= 0 {
		return m.predictHeld(n, l, s)
	}
	if label, err := m.chain(l, s); err != nil {
		return label, err
	}
	if m.active(l) >= 0 {
		return "declare-supersede", nil
	}
	return "declare-new", nil
}

func (h *cmHarness) declaredEvent(at time.Time, d PackLevelDef) shared.Event {
	return CatalogItemPackagingDeclared{Header: shared.Header{Version: h.m.version, At: at}, CatalogItemID: "item-1",
		Level: d.Level, GTIN: d.GTIN, ChildGTIN: d.ChildGTIN, UnitsPerPack: d.UnitsPerPack, DeclaredAt: at}
}

// applyDeclare updates the model for an accepted declaration and returns its events.
func (h *cmHarness) applyDeclare(label string, l PackLevel, s PackSpec, now time.Time) []shared.Event {
	at := cmAt(now)
	switch label {
	case "declare-identical":
		return nil
	case "declare-dims":
		n := h.m.byGTIN(s.GTIN)
		d := &h.m.defs[n]
		d.LengthMm, d.WidthMm, d.HeightMm, d.GrossWeightG = s.LengthMm, s.WidthMm, s.HeightMm, s.GrossWeightG
		h.m.version++
		return []shared.Event{h.declaredEvent(at, *d)}
	}
	h.m.version++
	var events []shared.Event
	if old := h.m.active(l); old >= 0 {
		events = append(events, h.retireDef(old, now))
	}
	d := PackLevelDef{Level: l, GTIN: s.GTIN, ChildGTIN: s.ChildGTIN, UnitsPerPack: s.UnitsPerPack, LengthMm: s.LengthMm,
		WidthMm: s.WidthMm, HeightMm: s.HeightMm, GrossWeightG: s.GrossWeightG, Active: true, DeclaredAt: at}
	h.m.defs = append(h.m.defs, d)
	return append(events, h.declaredEvent(at, d))
}

func (h *cmHarness) run(t *rapid.T, l PackLevel, s PackSpec) {
	now := h.tick(t)
	label, want := h.m.predictDeclare(l, s)
	events, err := h.it.DeclarePackLevel(l, s, now)
	h.expect(t, label, events, err, want, func() []shared.Event { return h.applyDeclare(label, l, s, now) })
}

// redeclareHeld: a held GTIN again, at its own level with the same count (in-place dims or
// the identical declaration), with another count or child, or at another level.
func (h *cmHarness) redeclareHeld(t *rapid.T) {
	if len(h.m.defs) == 0 {
		h.declare(t)
		return
	}
	d := rapid.SampledFrom(h.m.defs).Draw(t, "held")
	l, s := d.Level, PackSpec{GTIN: d.GTIN, ChildGTIN: d.ChildGTIN, UnitsPerPack: d.UnitsPerPack,
		LengthMm: d.LengthMm, WidthMm: d.WidthMm, HeightMm: d.HeightMm, GrossWeightG: d.GrossWeightG}
	switch rapid.IntRange(0, 8).Draw(t, "change") {
	case 0:
		l = rapid.SampledFrom(cmLevels).Draw(t, "otherLevel")
	case 1:
		s.UnitsPerPack *= 2
	case 2:
		s.ChildGTIN = rapid.SampledFrom(cmPool).Draw(t, "otherChild")
	case 3, 4:
	default:
		child := PackLevelDef{UnitsPerPack: 1}
		if n := h.m.byGTIN(d.ChildGTIN); n >= 0 {
			child = h.m.defs[n]
		}
		cmDims(t, &s)
		s.GrossWeightG = cmWeight(t, s, child)
	}
	h.run(t, l, s)
}

// cmBreaks each break one RestorePackaged invariant of a valid snapshot and pack levels.
var cmBreaks = []func(s *Snapshot, defs *[]PackLevelDef){
	func(s *Snapshot, _ *[]PackLevelDef) { s.ID = "bad id" },
	func(s *Snapshot, _ *[]PackLevelDef) { s.State = "GONE" },
	func(s *Snapshot, _ *[]PackLevelDef) { s.Title = " padded" },
	func(s *Snapshot, _ *[]PackLevelDef) { s.WeightG = 0 },
	func(s *Snapshot, _ *[]PackLevelDef) { s.HeightMm = MaxDimension + 1 },
	func(s *Snapshot, _ *[]PackLevelDef) { s.Version = 0 },
	func(_ *Snapshot, defs *[]PackLevelDef) {
		*defs = append(*defs, PackLevelDef{Level: "BOX", GTIN: cmPool[5], UnitsPerPack: 1, Active: true})
	},
	func(_ *Snapshot, defs *[]PackLevelDef) {
		*defs = append(*defs, PackLevelDef{Level: PackLevelEach, GTIN: cmPool[4], UnitsPerPack: 1, Active: true},
			PackLevelDef{Level: PackLevelEach, GTIN: cmPool[4], UnitsPerPack: 1})
	},
	func(_ *Snapshot, defs *[]PackLevelDef) {
		g1, _ := gs1.NewGTIN("0304109009991")
		g2, _ := gs1.NewGTIN("0304109009992")
		*defs = append(*defs, PackLevelDef{Level: PackLevelEach, GTIN: g1, UnitsPerPack: 1, Active: true},
			PackLevelDef{Level: PackLevelEach, GTIN: g2, UnitsPerPack: 1, Active: true})
	},
}

// corrupt: RestorePackaged refuses a row that breaks exactly one invariant.
func (h *cmHarness) corrupt(t *rapid.T) {
	i := rapid.IntRange(0, len(cmBreaks)-1).Draw(t, "break")
	s, defs := h.it.Snapshot(), h.it.PackLevels()
	cmBreaks[i](&s, &defs)
	if it, err := RestorePackaged(s, defs); !errors.Is(err, shared.ErrInvalidSnapshot) || it != nil {
		t.Fatalf("break %d: RestorePackaged = %v, %v; want ErrInvalidSnapshot", i, it, err)
	}
	h.cov.hit("corrupt")
}
