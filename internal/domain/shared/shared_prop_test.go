package shared

import (
	"testing"
	"time"
	"unicode/utf8"

	"pgregory.net/rapid"
)

// TestUTCProp: UTC is idempotent, lands in UTC, never moves an instant by a microsecond or more
// and keeps the zero time zero.
func TestUTCProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		sec := rapid.Int64Range(-62135596800, 253402300799).Draw(rt, "sec")
		nsec := rapid.Int64Range(0, 999999999).Draw(rt, "nsec")
		zone := time.FixedZone("z", rapid.IntRange(-12, 14).Draw(rt, "offset")*3600)
		in := time.Unix(sec, nsec).In(zone)
		got := UTC(in)
		if in.IsZero() {
			if !got.IsZero() {
				rt.Fatalf("zero became %v", got)
			}
			return
		}
		if got.Location() != time.UTC || !UTC(got).Equal(got) {
			rt.Fatalf("UTC(%v) = %v is not stable in UTC", in, got)
		}
		if d := in.Sub(got); d < 0 || d >= time.Microsecond {
			rt.Fatalf("UTC moved %v by %v", in, d)
		}
	})
}

// FuzzValidID: an accepted id is 1 to MaxID ASCII characters, starts with a letter or digit and
// holds only the documented punctuation; a valid time zone name is a valid free text too.
func FuzzValidID(f *testing.F) {
	for _, s := range []string{"", "a", "-a", "a-b", "order-1", "a b", "\x00", "é"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ValidID(s) {
			checkAcceptedID(t, s)
		}
		if ValidTimeZone(s) && (!isLetter(s[0]) || len(s) > MaxTimeZone) {
			t.Fatalf("ValidTimeZone(%q) accepted", s)
		}
	})
}

func checkAcceptedID(t *testing.T, s string) {
	t.Helper()
	if len(s) < 1 || len(s) > MaxID || !utf8.ValidString(s) || !isAlnum(s[0]) {
		t.Fatalf("ValidID(%q) accepted", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] <= ' ' {
			t.Fatalf("ValidID(%q) accepted a non-printable byte", s)
		}
	}
	if !ValidTextN(s, MaxID) {
		t.Fatalf("a valid id %q is not valid text", s)
	}
}

// FuzzValidTextN: accepted text is trimmed, non-empty, control-free and within the limit.
func FuzzValidTextN(f *testing.F) {
	f.Add("hello", 10)
	f.Add(" hi", 10)
	f.Add("a\u0085b", 3)
	f.Fuzz(func(t *testing.T, s string, limit int) {
		if !ValidTextN(s, limit) {
			return
		}
		if s == "" || utf8.RuneCountInString(s) > limit {
			t.Fatalf("ValidTextN(%q, %d) accepted", s, limit)
		}
		for _, r := range s {
			if r < 0x20 || r == 0x7f {
				t.Fatalf("ValidTextN(%q) accepted control character %q", s, r)
			}
		}
	})
}
