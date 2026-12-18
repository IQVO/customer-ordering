package customerorder

import (
	"strings"
	"testing"
	"time"
)

// FuzzValidConsolidationKey: an accepted key is empty or exactly 64 lower-case hex characters, so it
// is also safe as the hex form of a digest and never carries upper case or separators.
func FuzzValidConsolidationKey(f *testing.F) {
	f.Add("")
	f.Add(strings.Repeat("a", 64))
	f.Add(strings.Repeat("0123456789abcdef", 4))
	f.Add(strings.Repeat("A", 64))
	f.Add(strings.Repeat("g", 64))
	f.Add(strings.Repeat("0", 63))
	f.Fuzz(func(t *testing.T, k string) {
		want := k == "" || len(k) == ConsolidationKeyLen && strings.Trim(k, "0123456789abcdef") == ""
		if got := ValidConsolidationKey(k); got != want {
			t.Fatalf("ValidConsolidationKey(%q) = %v, want %v", k, got, want)
		}
	})
}

// FuzzCheckChoice: the chosen delivery day belongs to a CONSOLIDATED group only, and an accepted day
// is a real calendar date written exactly YYYY-MM-DD (it parses and formats back to itself).
func FuzzCheckChoice(f *testing.F) {
	for _, s := range []string{"", "2026-10-23", "2026-02-30", "2026-1-5", " 2026-10-23", "2026-10-23\n", "0000-01-01", "+2026-10-23"} {
		f.Add(s, true)
		f.Add(s, false)
	}
	f.Fuzz(func(t *testing.T, day string, consolidated bool) {
		tier := TierNextDay
		if consolidated {
			tier = TierConsolidated
		}
		eligible := true
		err := checkChoice(tier, day, &eligible)
		if !consolidated && err == nil {
			t.Fatalf("a %s group accepted a consolidation answer", tier)
		}
		if err := checkChoice(tier, day, nil); err == nil && day != "" {
			if !consolidated {
				t.Fatalf("a %s group accepted the chosen day %q", tier, day)
			}
			if d, perr := time.Parse(deliveryDayLayout, day); perr != nil || d.Format(deliveryDayLayout) != day {
				t.Fatalf("accepted the chosen day %q", day)
			}
		}
	})
}
