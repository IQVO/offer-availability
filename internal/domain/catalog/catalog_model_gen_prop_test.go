package catalog

import (
	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared/gs1"
)

// The generators of the catalogue model: a declaration starts as the next valid step of the
// chain (the level above the top active one, its child the active level just below, a count
// of two or three children, a weight that covers the contents) and then, in half the draws,
// breaks exactly ONE rule, so every check of ADR 0006 is reached without the chain being
// smothered by random noise.

const (
	cmFaultNone = iota
	cmFaultLevel
	cmFaultGTIN
	cmFaultUnits
	cmFaultUnitsMax
	cmFaultEach
	cmFaultMin2
	cmFaultChild
	cmFaultDims
	cmFaultChainOrder
	cmFaultChainUnits
	cmFaultChainWeight
	cmFaultHeldGTIN
	cmFaults
)

// next is the level just above the top active one (PALLET when the chain is complete).
func (m cmModel) next() PackLevel {
	n := 0
	for i, l := range cmLevels {
		if m.active(l) >= 0 {
			n = i + 1
		}
	}
	return cmLevels[min(n, len(cmLevels)-1)]
}

// below is the highest active level under l, if any.
func (m cmModel) below(l PackLevel) (PackLevelDef, bool) {
	var best PackLevelDef
	ok := false
	for _, d := range m.defs {
		if d.Active && cmRank(d.Level) < cmRank(l) && (!ok || cmRank(d.Level) > cmRank(best.Level)) {
			best, ok = d, true
		}
	}
	return best, ok
}

// freeGTIN prefers a pool GTIN the item does not hold yet.
func (h *cmHarness) freeGTIN(t *rapid.T) gs1.GTIN {
	var free []gs1.GTIN
	for _, g := range cmPool {
		if h.m.byGTIN(g) < 0 {
			free = append(free, g)
		}
	}
	if len(free) == 0 {
		return rapid.SampledFrom(cmPool).Draw(t, "gtin")
	}
	return rapid.SampledFrom(free).Draw(t, "freeGTIN")
}

// validStep is the next valid declaration at l (child is the zero def for EACH).
func (h *cmHarness) validStep(t *rapid.T, l PackLevel) (PackSpec, PackLevelDef) {
	s := PackSpec{GTIN: h.freeGTIN(t), UnitsPerPack: 1}
	child := PackLevelDef{UnitsPerPack: 1}
	if l != PackLevelEach {
		if d, ok := h.m.below(l); ok {
			child = d
		}
		s.ChildGTIN = child.GTIN
		if s.ChildGTIN.IsZero() {
			s.ChildGTIN = rapid.SampledFrom(cmPool).Draw(t, "orphanChild")
		}
		s.UnitsPerPack = child.UnitsPerPack * rapid.IntRange(2, 3).Draw(t, "ratio")
	}
	if rapid.Bool().Draw(t, "withDims") {
		s.LengthMm, s.WidthMm, s.HeightMm = rapid.IntRange(1, 50).Draw(t, "l"), rapid.IntRange(1, 50).Draw(t, "w"), rapid.IntRange(1, 50).Draw(t, "h")
	}
	s.GrossWeightG = cmWeight(t, s, child)
	return s, child
}

// cmWeight: absent, exactly what the contents weigh, or more; an EACH weighs 1..30 g.
func cmWeight(t *rapid.T, s PackSpec, child PackLevelDef) int {
	need := (s.UnitsPerPack / max(child.UnitsPerPack, 1)) * child.GrossWeightG
	switch rapid.IntRange(0, 3).Draw(t, "weightKind") {
	case 0:
		return 0
	case 1:
		return max(need, 1)
	}
	return need + rapid.IntRange(1, 30).Draw(t, "extra")
}

// declare: the next valid step of the chain, with at most one fault injected.
func (h *cmHarness) declare(t *rapid.T) {
	l := h.m.next()
	if rapid.IntRange(0, 2).Draw(t, "anyLevel") == 0 {
		l = rapid.SampledFrom(cmLevels).Draw(t, "level")
	}
	fault := cmFaultNone
	if rapid.Bool().Draw(t, "faulty") {
		fault = rapid.IntRange(cmFaultLevel, cmFaults-1).Draw(t, "fault")
	}
	if fault == cmFaultEach {
		l = PackLevelEach
	}
	if (fault == cmFaultMin2 || fault == cmFaultChild || fault == cmFaultChainUnits || fault == cmFaultChainWeight || fault == cmFaultChainOrder) && l == PackLevelEach {
		l = PackLevelInner
	}
	s, child := h.validStep(t, l)
	h.inject(t, fault, &l, &s, child)
	h.run(t, l, s)
}

// inject breaks the one rule fault names.
func (h *cmHarness) inject(t *rapid.T, fault int, l *PackLevel, s *PackSpec, child PackLevelDef) {
	switch fault {
	case cmFaultLevel:
		*l = rapid.SampledFrom([]PackLevel{"", "BOX", "each"}).Draw(t, "badLevel")
	case cmFaultGTIN:
		s.GTIN = gs1.GTIN{}
	case cmFaultUnits:
		s.UnitsPerPack = rapid.SampledFrom([]int{0, -1, MaxPackQuantity + 1}).Draw(t, "badUnits")
	case cmFaultUnitsMax:
		s.UnitsPerPack = MaxPackQuantity
	case cmFaultEach:
		if rapid.Bool().Draw(t, "eachUnits") {
			s.UnitsPerPack = 2
		} else {
			s.ChildGTIN = rapid.SampledFrom(cmPool).Draw(t, "eachChild")
		}
	case cmFaultMin2:
		s.UnitsPerPack = 1
	case cmFaultChild:
		s.ChildGTIN = gs1.GTIN{}
	case cmFaultDims:
		cmBadDims(t, s)
	case cmFaultChainOrder:
		h.badChild(t, *l, s)
	case cmFaultChainUnits:
		s.UnitsPerPack = child.UnitsPerPack*rapid.IntRange(1, 3).Draw(t, "badRatio") + rapid.IntRange(0, 1).Draw(t, "plusOne")
		if s.UnitsPerPack < 2 {
			s.UnitsPerPack = 3
		}
	case cmFaultChainWeight:
		need := (s.UnitsPerPack / max(child.UnitsPerPack, 1)) * child.GrossWeightG
		s.GrossWeightG = max(need-rapid.IntRange(1, 2).Draw(t, "short"), 1)
	case cmFaultHeldGTIN:
		s.GTIN = rapid.SampledFrom(cmPool).Draw(t, "heldGTIN")
	}
}

// badChild names a child that is not an active lower level: the level itself or a higher
// one, a retired level, or a GTIN the item does not hold.
func (h *cmHarness) badChild(t *rapid.T, l PackLevel, s *PackSpec) {
	var bad []gs1.GTIN
	for _, d := range h.m.defs {
		if !d.Active || cmRank(d.Level) >= cmRank(l) {
			bad = append(bad, d.GTIN)
		}
	}
	for _, g := range cmPool {
		if h.m.byGTIN(g) < 0 && g != s.GTIN {
			bad = append(bad, g)
		}
	}
	if len(bad) > 0 {
		s.ChildGTIN = rapid.SampledFrom(bad).Draw(t, "badChild")
	}
}

// cmBadDims: a negative or too large dimension or weight, or only some of the three.
func cmBadDims(t *rapid.T, s *PackSpec) {
	v := rapid.SampledFrom([]int{-1, MaxDimension + 1}).Draw(t, "badValue")
	switch rapid.IntRange(0, 4).Draw(t, "badDims") {
	case 0:
		s.LengthMm = v
	case 1:
		s.WidthMm = v
	case 2:
		s.HeightMm = v
	case 3:
		s.GrossWeightG = v
	default:
		s.LengthMm, s.WidthMm, s.HeightMm = 10, 0, rapid.IntRange(0, 10).Draw(t, "third")
	}
}

// cmDims redraws the dimensions of a held level: none, all three, or a broken set.
func cmDims(t *rapid.T, s *PackSpec) {
	switch rapid.IntRange(0, 4).Draw(t, "dimsKind") {
	case 0:
		s.LengthMm, s.WidthMm, s.HeightMm = 0, 0, 0
	case 1:
		cmBadDims(t, s)
	default:
		s.LengthMm, s.WidthMm, s.HeightMm = rapid.IntRange(1, 50).Draw(t, "l"), rapid.IntRange(1, 50).Draw(t, "w"), rapid.IntRange(1, 50).Draw(t, "h")
	}
}
