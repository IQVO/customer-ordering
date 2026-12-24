package analyticsstore_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/adapters/outbound/analyticsstore"
	"github.com/claudioed/customer-ordering/internal/analytics/report"
)

// Replay properties of the analytical projection (class C, ADR 0018), over the memory twin
// that the contract (contract_test.go) holds to the Postgres store's semantics: replaying the
// stream gives the same model; a CloudEvent id seen before does nothing (Apply reports
// applied=false); the same fact under a new id (an order placed once, a notice key counted
// once) does not count twice; and delivery order does not matter for any aggregate.

var rpBase = time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)

// rpStream draws a stream of facts about four orders over three days, with re-published facts
// (same order or notice key under a fresh event id).
func rpStream(t *rapid.T) []report.Event {
	var out []report.Event
	at := func(label string) time.Time {
		return rpBase.Add(time.Duration(rapid.IntRange(0, 3*24*60-1).Draw(t, label)) * time.Minute)
	}
	for o := range 4 {
		if rapid.IntRange(0, 3).Draw(t, "placed") == 0 {
			continue
		}
		groups := rapid.IntRange(1, 3).Draw(t, "groups")
		out = append(out, report.Event{
			Kind: report.KindOrderPlaced, OrderID: fmt.Sprintf("o-%d", o), OccurredAt: at("placedAt"), GroupCount: groups,
			ConsolidatedGroups: rapid.IntRange(0, groups).Draw(t, "consolidated"), PickupPoint: rapid.Bool().Draw(t, "pickup"),
		})
	}
	for range rapid.IntRange(0, 5).Draw(t, "cancellations") {
		out = append(out, report.Event{Kind: report.KindOrderCancelled, OrderID: fmt.Sprintf("o-%d", rapid.IntRange(0, 3).Draw(t, "cancelOrder")), OccurredAt: at("cancelledAt")})
	}
	for k := range rapid.IntRange(0, 6).Draw(t, "notices") {
		out = append(out, report.Event{
			Kind: report.KindNoticeDecided, OrderID: "o-0", OccurredAt: at("decidedAt"), NoticeKey: fmt.Sprintf("key-%d", k),
			Family: rapid.SampledFrom([]string{"GROUP_SHIPPED", "GROUP_LOST", "DELAY_EXPECTED", "SOMETHING_NEW"}).Draw(t, "family"),
		})
	}
	for i := range out {
		out[i].EventID = fmt.Sprintf("ev-%d", i)
		out[i].At = out[i].OccurredAt.Add(time.Duration(rapid.IntRange(0, 90).Draw(t, "lag")) * time.Minute)
	}
	for _, e := range slices.Clone(out) {
		if (e.Kind != report.KindOrderCancelled) && rapid.IntRange(0, 3).Draw(t, "republish") == 0 {
			e.EventID += "-again" // the same fact re-published under a new id
			out = append(out, e)
		}
	}
	return out
}

// rpView is everything the reader port answers.
type rpView struct {
	Placed    []report.PlacedDay
	Cancelled []report.CancelledDay
	Notices   []report.NoticeDay
	Last      time.Time
}

func rpRead(t *rapid.T, s store) rpView {
	r := report.Range{From: rpBase, To: rpBase.Add(72 * time.Hour)}
	p, err1 := s.PlacedOrders(ctx, r)
	c, err2 := s.CancelledOrders(ctx, r)
	n, err3 := s.NoticesDecided(ctx, r)
	last, err4 := s.LastEventAt(ctx)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		t.Fatalf("read: %v %v %v %v", err1, err2, err3, err4)
	}
	v := rpView{Placed: p, Cancelled: c, Notices: n}
	if last != nil {
		v.Last = last.UTC()
	}
	return v
}

func rpDayOf(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }

// rpExpect is the model: aggregates computed directly from the facts, first fact per order and
// per notice key, distinct cancelled orders per day.
func rpExpect(events []report.Event) rpView {
	v := rpView{Placed: []report.PlacedDay{}, Cancelled: []report.CancelledDay{}, Notices: []report.NoticeDay{}}
	placed, keys, cancelled := map[string]bool{}, map[string]bool{}, map[time.Time]map[string]bool{}
	notices := map[[2]string]int{}
	for _, e := range events {
		if e.At.After(v.Last) {
			v.Last = e.At
		}
		day := rpDayOf(e.OccurredAt)
		switch {
		case e.Kind == report.KindOrderPlaced && !placed[e.OrderID]:
			placed[e.OrderID] = true
			v.Placed = rpAddPlaced(v.Placed, day, e)
		case e.Kind == report.KindOrderCancelled:
			if cancelled[day] == nil {
				cancelled[day] = map[string]bool{}
			}
			cancelled[day][e.OrderID] = true
		case e.Kind == report.KindNoticeDecided && !keys[e.NoticeKey]:
			keys[e.NoticeKey] = true
			notices[[2]string{day.Format(time.RFC3339), report.NormalizeFamily(e.Family)}]++
		}
	}
	for day, set := range cancelled {
		v.Cancelled = append(v.Cancelled, report.CancelledDay{Day: day, Orders: len(set)})
	}
	for k, n := range notices {
		day, _ := time.Parse(time.RFC3339, k[0])
		v.Notices = append(v.Notices, report.NoticeDay{Day: day, Family: k[1], Count: n})
	}
	slices.SortFunc(v.Placed, func(a, b report.PlacedDay) int { return a.Day.Compare(b.Day) })
	slices.SortFunc(v.Cancelled, func(a, b report.CancelledDay) int { return a.Day.Compare(b.Day) })
	slices.SortFunc(v.Notices, func(a, b report.NoticeDay) int {
		if c := a.Day.Compare(b.Day); c != 0 {
			return c
		}
		return strings.Compare(a.Family, b.Family)
	})
	return v
}

func rpAddPlaced(days []report.PlacedDay, day time.Time, e report.Event) []report.PlacedDay {
	i := slices.IndexFunc(days, func(d report.PlacedDay) bool { return d.Day.Equal(day) })
	if i < 0 {
		days, i = append(days, report.PlacedDay{Day: day}), len(days)
	}
	d := &days[i]
	d.Orders++
	if e.ConsolidatedGroups > 0 {
		d.Consolidated++
	}
	if e.PickupPoint {
		d.Pickup++
	}
	if e.GroupCount >= 2 {
		d.Split++
	}
	return days
}

// rpApply applies events; each must report applied=fresh (a new id applies, a seen id is a no-op).
func rpApply(t *rapid.T, s store, events []report.Event, fresh bool) {
	for _, e := range events {
		if applied, err := s.Apply(ctx, e); err != nil || applied != fresh {
			t.Fatalf("Apply(%s) = %v, %v; want applied=%v", e.EventID, applied, err, fresh)
		}
	}
}

func rpCompare(t *rapid.T, when string, s store, want rpView) {
	if got := rpRead(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s\n got %+v\nwant %+v", when, got, want)
	}
}

// TestProjectionReplayProp: the memory projection equals the model after the stream, after a
// redelivery of any events in any order (each redelivered id reports applied=false and changes
// nothing), and a store fed a shuffled stream answers exactly the same.
func TestProjectionReplayProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		events := rpStream(rt)
		want := rpExpect(events)
		s := analyticsstore.NewMemoryStore()
		rpApply(rt, s, events, true)
		rpCompare(rt, "after the stream", s, want)
		if len(events) > 0 {
			rpApply(rt, s, rapid.SliceOf(rapid.SampledFrom(events)).Draw(rt, "redelivered"), false)
		}
		rpCompare(rt, "after a redelivery", s, want)
		other := analyticsstore.NewMemoryStore()
		rpApply(rt, other, rapid.Permutation(events).Draw(rt, "shuffled"), true)
		rpCompare(rt, "after the shuffled stream", other, want)
	})
}
