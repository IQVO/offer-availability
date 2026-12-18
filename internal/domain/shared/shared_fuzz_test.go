package shared

import (
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var fzIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// FuzzValidIDMatchesItsDocumentedGrammar: ValidID is exactly the grammar of its doc comment
// (1..64 characters from A-Z a-z 0-9 . _ : -, starting with a letter or a digit), checked against
// an independent regular expression.
func FuzzValidIDMatchesItsDocumentedGrammar(f *testing.F) {
	for _, s := range []string{"", "a", "-a", "a-", "item-1", "A.b_c:d", "é", "a b", "a\n", strings.Repeat("a", 64), strings.Repeat("a", 65)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, want := ValidID(s), fzIDPattern.MatchString(s); got != want {
			t.Fatalf("ValidID(%q) = %v, the documented grammar says %v", s, got, want)
		}
	})
}

// FuzzValidTextRules: an accepted text is trimmed, within MaxText characters and free of control
// characters; ValidTextN is monotone in its limit.
func FuzzValidTextRules(f *testing.F) {
	for _, s := range []string{"", " ", "a", " a", "a ", "a\tb", "a\x7f", "héllo", strings.Repeat("é", 100), strings.Repeat("é", 101)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ValidText(s) {
			if s == "" || s != strings.TrimSpace(s) || utf8.RuneCountInString(s) > MaxText || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				t.Fatalf("ValidText(%q) accepted a text that breaks the rule", s)
			}
		}
		if ValidTextN(s, 10) && !ValidTextN(s, 11) {
			t.Fatalf("ValidTextN(%q) is not monotone in its limit", s)
		}
	})
}

// FuzzUTCIsCanonical: UTC is idempotent, keeps the zero time zero, lands in UTC at microsecond
// precision and never moves an instant by a microsecond or more.
func FuzzUTCIsCanonical(f *testing.F) {
	f.Add(int64(0), int64(0), int32(0))
	f.Add(int64(1760000000), int64(123456789), int32(-3*3600))
	f.Add(int64(-62135596800), int64(0), int32(0))
	f.Fuzz(func(t *testing.T, sec, nsec int64, offset int32) {
		in := time.Unix(sec, nsec%1_000_000_000).In(time.FixedZone("z", int(offset)%86400))
		got := UTC(in)
		if in.IsZero() {
			if !got.IsZero() {
				t.Fatalf("UTC(zero) = %v", got)
			}
			return
		}
		if got.Location() != time.UTC || got.Nanosecond()%1000 != 0 || !UTC(got).Equal(got) {
			t.Fatalf("UTC(%v) = %v is not canonical", in, got)
		}
		if d := in.Sub(got); d < 0 || d >= time.Microsecond {
			t.Fatalf("UTC(%v) = %v moved the instant by %v", in, got, d)
		}
	})
}
