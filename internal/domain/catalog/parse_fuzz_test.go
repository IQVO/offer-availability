package catalog

import (
	"errors"
	"testing"
)

// FuzzParsePackLevel: exactly the four documented spellings are accepted, and Parse(String(x)) == x.
func FuzzParsePackLevel(f *testing.F) {
	for _, s := range []string{"", "EACH", "each", "INNER", "CASE", "PALLET", "PALLET ", "BOX"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l, err := ParsePackLevel(s)
		want := s == "EACH" || s == "INNER" || s == "CASE" || s == "PALLET"
		if (err == nil) != want {
			t.Fatalf("ParsePackLevel(%q) err = %v, accepted spellings are EACH, INNER, CASE, PALLET", s, err)
		}
		if err != nil {
			if !errors.Is(err, ErrInvalidPackLevel) || l != "" {
				t.Fatalf("ParsePackLevel(%q) = %q, %v: want the empty level and ErrInvalidPackLevel", s, l, err)
			}
			return
		}
		if string(l) != s || !l.Valid() {
			t.Fatalf("ParsePackLevel(%q) = %q does not round-trip", s, l)
		}
	})
}

// FuzzParseGTINRejectsVariableMeasure: an accepted GTIN is 14 digits that re-parse to the same
// value and never carries the variable-measure indicator 9; a rejection wraps ErrInvalidGTIN.
func FuzzParseGTINRejectsVariableMeasure(f *testing.F) {
	for _, s := range []string{"", "13041090004824", "03041090004827", "96385074", "93041090004820", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		g, err := ParseGTIN(s)
		if err != nil {
			if !errors.Is(err, ErrInvalidGTIN) || !g.IsZero() {
				t.Fatalf("ParseGTIN(%q) = %q, %v: want the zero GTIN and ErrInvalidGTIN", s, g, err)
			}
			return
		}
		if g.IsVariableMeasure() || len(g.String()) != 14 {
			t.Fatalf("ParseGTIN(%q) accepted %q", s, g)
		}
		if back, err := ParseGTIN(g.String()); err != nil || back != g {
			t.Fatalf("ParseGTIN(String(%q)) = %v, %v", s, back, err)
		}
	})
}
