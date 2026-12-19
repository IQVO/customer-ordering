package report_test

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/analytics/report"
)

// Stateless properties of the pure analytics read-model rules (class B, ADR 0018): reference
// oracles written over day numbers and plain loops, plus metamorphic and algebraic laws.

// rpDay is the UTC midnight n days after 2026-01-01.
func rpDay(n int) time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n) }

// rpBound is a drawn from/to value: a day, omitted, or malformed.
type rpBound struct {
	raw     string
	day     int
	given   bool
	invalid bool
}

func rpDrawBound(t *rapid.T, label string, today int) rpBound {
	switch rapid.IntRange(0, 7).Draw(t, label+"Kind") {
	case 0:
		return rpBound{}
	case 1:
		bad := rapid.SampledFrom([]string{"2026-13-01", "2026-02-30", "2026-1-05", "26-01-05", "today", "2026-01-05T00:00:00Z", " 2026-01-05"}).Draw(t, label+"Bad")
		return rpBound{raw: bad, given: true, invalid: true}
	}
	d := today + rapid.IntRange(-400, 40).Draw(t, label+"Offset")
	return rpBound{raw: rpDay(d).Format("2006-01-02"), day: d, given: true}
}

// rpExpectRange is the documented range rule over day numbers: `to` defaults to today and
// `from` to the 30 days ending on `to`; both are inclusive; from after to, or more than 366
// days, is refused. A malformed `to` is reported before a malformed `from`.
func rpExpectRange(from, to rpBound, today int) (first, last int, err error) {
	switch {
	case to.invalid:
		return 0, 0, report.ErrInvalidTo
	case from.invalid:
		return 0, 0, report.ErrInvalidFrom
	}
	last = today
	if to.given {
		last = to.day
	}
	first = last - 29
	if from.given {
		first = from.day
	}
	switch {
	case first > last:
		return 0, 0, report.ErrInvertedRange
	case last-first+1 > 366:
		return 0, 0, report.ErrRangeTooLarge
	}
	return first, last, nil
}

// TestParseRangeProp: ParseRange agrees with the day-number oracle for any combination of
// omitted, valid and malformed bounds and any clock reading in any zone; every refusal is a
// parameter error; an accepted range is half-open, starts and ends on UTC midnights and its
// first and last day print back the requested days.
func TestParseRangeProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		today := rapid.IntRange(0, 900).Draw(rt, "today")
		zone := time.FixedZone("Z", rapid.IntRange(-12, 14).Draw(rt, "zoneHours")*3600)
		now := rpDay(today).Add(time.Duration(rapid.IntRange(0, 24*60-1).Draw(rt, "minuteOfDay")) * time.Minute).In(zone)
		from, to := rpDrawBound(rt, "from", today), rpDrawBound(rt, "to", today)
		first, last, wantErr := rpExpectRange(from, to, today)
		r, err := report.ParseRange(from.raw, to.raw, now)
		if wantErr != nil {
			if !errors.Is(err, wantErr) || !report.IsParameterError(err) || r != (report.Range{}) {
				rt.Fatalf("ParseRange(%q, %q) = %+v, %v; want %v", from.raw, to.raw, r, err, wantErr)
			}
			return
		}
		want := report.Range{From: rpDay(first), To: rpDay(last + 1)}
		if err != nil || !r.From.Equal(want.From) || !r.To.Equal(want.To) {
			rt.Fatalf("ParseRange(%q, %q) = %+v, %v; want %+v", from.raw, to.raw, r, err, want)
		}
		if r.FirstDay() != rpDay(first).Format("2006-01-02") || r.LastDay() != rpDay(last).Format("2006-01-02") {
			rt.Fatalf("days %s..%s, want %s..%s", r.FirstDay(), r.LastDay(), rpDay(first).Format("2006-01-02"), rpDay(last).Format("2006-01-02"))
		}
	})
}

// rpTop is the naive oracle of BoundKinds: pick the largest count (the smallest kind on a tie)
// limit times by linear scan.
func rpTop(counts []report.KindCount, limit int) ([]report.KindCount, int) {
	rest := slices.Clone(counts)
	top := []report.KindCount{}
	for len(top) < limit && len(rest) > 0 {
		best := 0
		for i, k := range rest {
			if k.Count > rest[best].Count || k.Count == rest[best].Count && k.Kind < rest[best].Kind {
				best = i
			}
		}
		top = append(top, rest[best])
		rest = slices.Delete(rest, best, best+1)
	}
	other := 0
	for _, k := range rest {
		other += k.Count
	}
	return top, other
}

var rpKinds = []string{"DELAY_EXPECTED", "ETA_WINDOW_ASSIGNED", "DELIVERY_POINT_ADVISORY", "GROUP_SHIPPED", "GROUP_DELIVERED", "GROUP_LOST", "GROUP_RETURNED", "UNRECOGNISED"}

func rpDrawCounts(t *rapid.T, label string) []report.KindCount {
	kinds := rapid.SliceOfNDistinct(rapid.SampledFrom(rpKinds), 0, len(rpKinds), rapid.ID[string]).Draw(t, label+"Kinds")
	out := make([]report.KindCount, len(kinds))
	for i, k := range kinds {
		out[i] = report.KindCount{Kind: k, Count: rapid.IntRange(0, 6).Draw(t, label+"Count")} // small counts: many ties
	}
	return out
}

// TestBoundKindsProp: BoundKinds equals the linear-scan oracle, never modifies its input and
// never returns nil; the top and the remainder together count every notice.
func TestBoundKindsProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		counts := rpDrawCounts(rt, "")
		limit := rapid.IntRange(0, len(rpKinds)+1).Draw(rt, "limit")
		before := slices.Clone(counts)
		top, other := report.BoundKinds(counts, limit)
		wantTop, wantOther := rpTop(counts, limit)
		if top == nil || !reflect.DeepEqual(top, wantTop) || other != wantOther {
			rt.Fatalf("BoundKinds(%v, %d) = %v, %d; want %v, %d", counts, limit, top, other, wantTop, wantOther)
		}
		if !reflect.DeepEqual(counts, before) {
			rt.Fatalf("BoundKinds modified its input: %v -> %v", before, counts)
		}
	})
}

// rpInputs draws the three reader aggregates of up to six days: one placed row per day, any
// number of cancellation rows per day, one notice row per (day, family).
func rpInputs(t *rapid.T) ([]report.PlacedDay, []report.CancelledDay, []report.NoticeDay) {
	var placed []report.PlacedDay
	for _, d := range rapid.SliceOfNDistinct(rapid.IntRange(0, 5), 0, 6, rapid.ID[int]).Draw(t, "placedDays") {
		n := rapid.IntRange(0, 20).Draw(t, "orders")
		placed = append(placed, report.PlacedDay{
			Day: rpDay(d), Orders: n, Consolidated: rapid.IntRange(0, n).Draw(t, "consolidated"),
			Pickup: rapid.IntRange(0, n).Draw(t, "pickup"), Split: rapid.IntRange(0, n).Draw(t, "split"),
		})
	}
	var cancelled []report.CancelledDay
	for range rapid.IntRange(0, 6).Draw(t, "cancelRows") {
		cancelled = append(cancelled, report.CancelledDay{Day: rpDay(rapid.IntRange(0, 5).Draw(t, "cancelDay")), Orders: rapid.IntRange(0, 9).Draw(t, "cancelled")})
	}
	var notices []report.NoticeDay
	for d := range 6 {
		for _, k := range rpDrawCounts(t, fmt.Sprintf("day%d", d)) {
			if rapid.IntRange(0, 2).Draw(t, "noticeDay") == 0 {
				notices = append(notices, report.NoticeDay{Day: rpDay(d), Family: k.Kind, Count: k.Count})
			}
		}
	}
	return placed, cancelled, notices
}

// rpExpectRows is the oracle of Build: one row per day that appears in any input, by day.
func rpExpectRows(placed []report.PlacedDay, cancelled []report.CancelledDay, notices []report.NoticeDay) []report.OrderingRow {
	out := []report.OrderingRow{}
	for d := range 6 {
		if row, seen := rpRowOf(rpDay(d), placed, cancelled, notices); seen {
			out = append(out, row)
		}
	}
	return out
}

// rpRowOf is one day's row, and whether any input mentions the day.
func rpRowOf(day time.Time, placed []report.PlacedDay, cancelled []report.CancelledDay, notices []report.NoticeDay) (report.OrderingRow, bool) {
	seen := false
	row := report.OrderingRow{Day: day}
	for _, p := range placed {
		if p.Day.Equal(day) {
			seen = true
			row.OrdersPlaced, row.ConsolidatedTierOrders, row.PickupPointOrders, row.SplitShipmentOrders = p.Orders, p.Consolidated, p.Pickup, p.Split
			if p.Orders > 0 {
				s := float64(p.Split) / float64(p.Orders)
				row.SplitShipmentShare = &s
			}
		}
	}
	var kinds []report.KindCount
	for _, c := range cancelled {
		if c.Day.Equal(day) {
			seen, row.OrdersCancelled = true, row.OrdersCancelled+c.Orders
		}
	}
	for _, n := range notices {
		if n.Day.Equal(day) {
			seen, row.NoticesDecided = true, row.NoticesDecided+n.Count
			kinds = append(kinds, report.KindCount{Kind: n.Family, Count: n.Count})
		}
	}
	row.NoticesByKind, row.NoticesOther = rpTop(kinds, 5)
	return row, seen
}

// TestBuildProp: Build equals the per-day oracle (sparse days in order, exact totals, at most
// five kinds plus the remainder, no share on a day without placed orders), and the order of
// the reader rows does not matter.
func TestBuildProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		placed, cancelled, notices := rpInputs(rt)
		got := report.Build(placed, cancelled, notices)
		if want := rpExpectRows(placed, cancelled, notices); !reflect.DeepEqual(got, want) {
			rt.Fatalf("Build\n got %+v\nwant %+v", got, want)
		}
		shuffled := report.Build(rapid.Permutation(placed).Draw(rt, "p"), rapid.Permutation(cancelled).Draw(rt, "c"), rapid.Permutation(notices).Draw(rt, "n"))
		if !reflect.DeepEqual(shuffled, got) {
			rt.Fatalf("Build depends on the order of the reader rows")
		}
	})
}

// TestShareAndFreshnessProp: Share is absent exactly when there is nothing to take a share of
// and multiplies back to the numerator; the freshness lag is never negative, is now - asOf when
// the clock is ahead, and asOf is reported in UTC at the same instant.
func TestShareAndFreshnessProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		num, den := rapid.IntRange(0, 1000).Draw(rt, "num"), rapid.IntRange(-3, 1000).Draw(rt, "den")
		s := report.Share(num, den)
		if (s == nil) != (den <= 0) || s != nil && math.Abs(*s*float64(den)-float64(num)) > 1e-9 {
			rt.Fatalf("Share(%d, %d) = %v", num, den, s)
		}
		asOf := rpDay(0).Add(time.Duration(rapid.IntRange(0, 1e6).Draw(rt, "asOf")) * time.Second).In(time.FixedZone("Z", 3600))
		now := asOf.Add(time.Duration(rapid.IntRange(-5000, 5000).Draw(rt, "lagSeconds")) * time.Second)
		f := report.ComputeFreshness(&asOf, now)
		want := math.Max(0, now.Sub(asOf).Seconds())
		if f.AsOf == nil || f.LagSeconds == nil || *f.LagSeconds != want || !f.AsOf.Equal(asOf) || f.AsOf.Location() != time.UTC {
			rt.Fatalf("ComputeFreshness(%s, %s) = %+v, want lag %v", asOf, now, f, want)
		}
		if none := report.ComputeFreshness(nil, now); none.AsOf != nil || none.LagSeconds != nil {
			rt.Fatalf("ComputeFreshness(nil) = %+v, want both nil", none)
		}
	})
}

// TestNormalizeFamilyProp: a family of the vocabulary is kept, anything else is UNRECOGNISED,
// and normalising twice changes nothing.
func TestNormalizeFamilyProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		f := rapid.OneOf(rapid.SampledFrom(report.NoticeFamilies()), rapid.String(), rapid.SampledFrom([]string{"group_lost", "GROUP_LOST ", ""})).Draw(rt, "family")
		got := report.NormalizeFamily(f)
		known := slices.Contains(report.NoticeFamilies(), f)
		if known && got != f || !known && got != report.UnrecognisedFamily() || report.NormalizeFamily(got) != got {
			rt.Fatalf("NormalizeFamily(%q) = %q (known=%v)", f, got, known)
		}
	})
}
