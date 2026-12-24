package catalog

import (
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/claudioed/offer-availability/internal/domain/shared/gs1"
)

func gs1Digits(n int) *rapid.Generator[string] {
	return rapid.StringOfN(rapid.RuneFrom([]rune("0123456789")), n, n, n)
}

// FuzzGS1ParseGTINRoundTrip: an accepted GTIN is its 14-digit, zero-padded spelling; parsing
// that spelling gives the same GTIN back, and the input is the tail of it.
func FuzzGS1ParseGTINRoundTrip(f *testing.F) {
	for _, s := range []string{"", "13041090004824", "03041090004827", "96385074", "00000000", "9638507", "1304109000482x", " 13041090004824"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		g, err := gs1.ParseGTIN(s)
		if err != nil {
			if !g.IsZero() {
				t.Fatalf("gs1.ParseGTIN(%q) returned %q with an error", s, g)
			}
			return
		}
		long := g.String()
		if len(long) != 14 || !gs1.ValidMod10(long) || !strings.HasSuffix(long, s) || strings.Trim(long, "0") == "" {
			t.Fatalf("gs1.ParseGTIN(%q) = %q breaks the 14-digit/check-digit/suffix/non-zero rule", s, long)
		}
		back, err := gs1.ParseGTIN(long)
		if err != nil || back != g {
			t.Fatalf("gs1.ParseGTIN(String(%q)) = %v, %v; want %v", s, back, err, g)
		}
	})
}

// FuzzGS1ParseSSCCRoundTrip: an accepted SSCC is exactly the 18 digits given, and re-parses to itself.
func FuzzGS1ParseSSCCRoundTrip(f *testing.F) {
	for _, s := range []string{"", "376104250021234569", "376104250021234560", "37610425002123456", "00000000000000000x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := gs1.ParseSSCC(s)
		if err != nil {
			if !v.IsZero() {
				t.Fatalf("gs1.ParseSSCC(%q) returned %q with an error", s, v)
			}
			return
		}
		back, err := gs1.ParseSSCC(v.String())
		if v.String() != s || err != nil || back != v || !gs1.ValidMod10(s) {
			t.Fatalf("gs1.ParseSSCC(%q) = %q does not round-trip (%v, %v)", s, v, back, err)
		}
	})
}

// TestGS1GTINSpellingsAreOneNumberProp: the check digit NewGTIN appends validates, the GTIN-8/12/13
// spellings of one number are equal to their zero-padded GTIN-14 (GTINs are comparable), and a
// single wrong digit is always caught by the mod-10 check.
func TestGS1GTINSpellingsAreOneNumberProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.SampledFrom([]int{7, 11, 12, 13}).Draw(t, "payloadLen")
		payload := gs1Digits(n).Draw(t, "payload")
		g, err := gs1.NewGTIN(payload)
		if strings.Trim(payload, "0") == "" {
			if err == nil {
				t.Fatalf("the all-zero payload %q gave GTIN %q", payload, g)
			}
			return
		}
		if err != nil {
			t.Fatalf("gs1.NewGTIN(%q): %v", payload, err)
		}
		cd, _ := gs1.Mod10CheckDigit(payload)
		short := payload + string(rune('0'+cd))
		parsed, err := gs1.ParseGTIN(short)
		if err != nil || parsed != g || g.CheckDigit() != cd {
			t.Fatalf("gs1.ParseGTIN(%q) = %v, %v; NewGTIN gave %v (check digit %d)", short, parsed, err, g, cd)
		}
		padded, err := gs1.ParseGTIN(strings.Repeat("0", 14-len(short)) + short)
		if err != nil || padded != g {
			t.Fatalf("the zero-padded spelling of %q parses to %v, %v; want %v", short, padded, err, g)
		}
		pos := rapid.IntRange(0, len(short)-1).Draw(t, "pos")
		delta := rapid.IntRange(1, 9).Draw(t, "delta")
		wrong := []byte(short)
		wrong[pos] = byte('0' + (int(wrong[pos]-'0')+delta)%10)
		if _, err := gs1.ParseGTIN(string(wrong)); err == nil {
			t.Fatalf("a single changed digit went undetected: %q -> %q", short, wrong)
		}
	})
}

// TestGS1SSCCCheckDigitProp: NewSSCC appends the check digit that ParseSSCC accepts, and a single
// wrong digit is always caught.
func TestGS1SSCCCheckDigitProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		payload := gs1Digits(17).Draw(t, "payload")
		s, err := gs1.NewSSCC(payload)
		if err != nil {
			t.Fatalf("gs1.NewSSCC(%q): %v", payload, err)
		}
		back, err := gs1.ParseSSCC(s.String())
		if err != nil || back != s || s.String()[:17] != payload || s.ExtensionDigit() != int(payload[0]-'0') {
			t.Fatalf("gs1.NewSSCC(%q) = %q does not round-trip (%v, %v)", payload, s, back, err)
		}
		pos := rapid.IntRange(0, 17).Draw(t, "pos")
		delta := rapid.IntRange(1, 9).Draw(t, "delta")
		wrong := []byte(s.String())
		wrong[pos] = byte('0' + (int(wrong[pos]-'0')+delta)%10)
		if _, err := gs1.ParseSSCC(string(wrong)); err == nil {
			t.Fatalf("a single changed digit went undetected: %q -> %q", s, wrong)
		}
	})
}
