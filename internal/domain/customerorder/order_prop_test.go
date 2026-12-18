package customerorder

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// propAllowedNext is the documented group-state graph: from a state, the states ONE command may
// reach (staying put is always allowed). DELIVERED is reachable from PROMISED, LOCKED and
// CANCELLATION_REQUESTED because shipping a group whose packages were all reported delivered
// before the shipment settles it at once (A21).
var propAllowedNext = map[GroupStatus][]GroupStatus{
	GroupPromised:              {GroupLocked, GroupShipped, GroupDelivered, GroupCancellationRequested, GroupCancelled},
	GroupLocked:                {GroupShipped, GroupDelivered, GroupCancelled},
	GroupCancellationRequested: {GroupLocked, GroupShipped, GroupDelivered, GroupCancelled},
	GroupShipped:               {GroupDelivered, GroupLost, GroupReturned},
	GroupDelivered:             nil,
	GroupLost:                  nil,
	GroupReturned:              nil,
	GroupCancelled:             nil,
}

var propTrackingPool = []string{"T1", "T2", "T3", "T4"}

// propOrderHarness fires random commands, with plausible and implausible arguments, at one order
// and checks what must hold whatever the order: a refused command changes nothing, a successful one
// raises the version by exactly one (or is a no-op), every group follows the state graph, the
// persisted form always restores, and repeating a command changes nothing more.
type propOrderHarness struct {
	o         *CustomerOrder
	groups    int
	last      int64
	cancelled time.Time
	// repeatMayBump is set around MarkInFulfillment on a CANCELLATION_REQUESTED group.
	repeatMayBump bool
}

func (h *propOrderHarness) groupNo(t *rapid.T) int {
	return rapid.IntRange(0, h.groups+1).Draw(t, "groupNo") // 0 and groups+1 are unknown groups
}

// instant draws a minute offset, and sometimes the zero time (always refused).
func (h *propOrderHarness) instant(t *rapid.T) time.Time {
	if rapid.IntRange(0, 9).Draw(t, "zeroTime") == 0 {
		return time.Time{}
	}
	return at(rapid.IntRange(0, 3000).Draw(t, "minute"))
}

// clock draws the "now" of the two commands that take it from the caller's clock rather than from
// an event (CancelOrder, CancelUnkeepableGroup): a clock never reads the zero time, and the domain
// does not validate it (PBT.md, Observations).
func (h *propOrderHarness) clock(t *rapid.T) time.Time {
	return at(rapid.IntRange(0, 3000).Draw(t, "minute"))
}

func (h *propOrderHarness) tracking(t *rapid.T) string {
	return rapid.SampledFrom(append([]string{"", " padded "}, propTrackingPool...)).Draw(t, "tracking")
}

// fire runs one command, checks the before/after relation, then runs it a second time.
func (h *propOrderHarness) fire(t *rapid.T, name string, cmd func() error) {
	before := h.o.Snapshot()
	err := cmd()
	after := h.o.Snapshot()
	switch {
	case err != nil:
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%s refused (%v) but changed the order", name, err)
		}
	case reflect.DeepEqual(before, after):
		// a documented no-op
	case after.Version != before.Version+1:
		t.Fatalf("%s changed the order but the version went %d -> %d", name, before.Version, after.Version)
	}
	h.checkTransitions(t, name, before, after)
	again := cmd()
	final := h.o.Snapshot()
	if h.repeatMayBump && final.Version == after.Version+1 {
		// documented exception (PBT.md, Observations): a lock recorded on a group whose cancellation is
		// requested bumps the version on every replay; nothing else may differ
		final.Version = after.Version
	}
	if !reflect.DeepEqual(after, final) {
		t.Fatalf("%s repeated (first err=%v, second err=%v) changed the order again", name, err, again)
	}
}

// checkTransitions: every group moved along an allowed edge.
func (h *propOrderHarness) checkTransitions(t *rapid.T, name string, before, after Snapshot) {
	for i, b := range before.Groups {
		a := after.Groups[i]
		if a.Status == b.Status {
			continue
		}
		if !slices.Contains(propAllowedNext[b.Status], a.Status) {
			t.Fatalf("%s moved group %d %s -> %s, which is not an allowed transition", name, b.GroupNo, b.Status, a.Status)
		}
	}
}

func (h *propOrderHarness) statusOf(groupNo int) GroupStatus {
	if i := h.o.indexByGroup(groupNo); i >= 0 {
		return h.o.groups[i].Status
	}
	return ""
}

func (h *propOrderHarness) lock(t *rapid.T) {
	g := h.groupNo(t)
	assignment := rapid.SampledFrom([]string{"as-1", "as-2", "bad id!", ""}).Draw(t, "assignment")
	when := h.instant(t)
	h.repeatMayBump = h.statusOf(g) == GroupCancellationRequested
	defer func() { h.repeatMayBump = false }()
	h.fire(t, "MarkInFulfillment", func() error { return h.o.MarkInFulfillment(g, assignment, "fc-1", when) })
}

func (h *propOrderHarness) ship(t *rapid.T) {
	g := h.groupNo(t)
	tns := rapid.SliceOfN(rapid.SampledFrom(append([]string{" padded "}, propTrackingPool...)), 0, 3).Draw(t, "tns")
	when := h.instant(t)
	h.fire(t, "MarkGroupShipped", func() error { return h.o.MarkGroupShipped(g, tns, when) })
}

func (h *propOrderHarness) deliver(t *rapid.T) {
	g, tn, when := h.groupNo(t), h.tracking(t), h.instant(t)
	h.fire(t, "MarkGroupDelivered", func() error { return h.o.MarkGroupDelivered(g, tn, when) })
}

func (h *propOrderHarness) lose(t *rapid.T) {
	g, tn, when := h.groupNo(t), h.tracking(t), h.instant(t)
	h.fire(t, "MarkGroupLost", func() error { return h.o.MarkGroupLost(g, tn, when) })
}

func (h *propOrderHarness) returned(t *rapid.T) {
	g, tn, when := h.groupNo(t), h.tracking(t), h.instant(t)
	h.fire(t, "MarkGroupReturned", func() error { return h.o.MarkGroupReturned(g, tn, when) })
}

func (h *propOrderHarness) confirmCancelled(t *rapid.T) {
	g, when := h.groupNo(t), h.instant(t)
	h.fire(t, "ConfirmGroupCancelled", func() error { return h.o.ConfirmGroupCancelled(g, when) })
}

func (h *propOrderHarness) refuseCancel(t *rapid.T) {
	g, when := h.groupNo(t), h.instant(t)
	reason := rapid.SampledFrom([]string{"", "in transit", "x\x00y"}).Draw(t, "reason")
	h.fire(t, "RefuseGroupCancellation", func() error { return h.o.RefuseGroupCancellation(g, reason, when) })
}

func (h *propOrderHarness) revise(t *rapid.T) {
	promise := rapid.SampledFrom([]string{"p-1", "p-2", "p-3", "p-4", "p-9"}).Draw(t, "promise")
	rev := rapid.IntRange(0, 4).Draw(t, "revision")
	earliest := rapid.IntRange(1000, 2000).Draw(t, "earliest")
	latest := earliest + rapid.IntRange(-100, 500).Draw(t, "span")
	tz := rapid.SampledFrom([]string{"", "America/Chicago", "not a zone!"}).Draw(t, "tz")
	h.fire(t, "UpdateGroupPromise", func() error {
		return h.o.UpdateGroupPromise(promise, rev, at(earliest), at(latest), at(600), "fc-2", tz)
	})
}

// cancelOrder checks the events too: CustomerOrderCancelled lists exactly the groups that moved
// from PROMISED to CANCELLATION_REQUESTED, and a repeat raises nothing.
func (h *propOrderHarness) cancelOrder(t *rapid.T) {
	reason := rapid.SampledFrom([]string{"changed my mind", "", " padded "}).Draw(t, "reason")
	when := h.clock(t)
	before := h.o.Snapshot()
	events, err := h.o.CancelOrder(reason, when)
	after := h.o.Snapshot()
	if err != nil && (len(events) != 0 || !reflect.DeepEqual(before, after)) {
		t.Fatalf("CancelOrder refused (%v) but raised %d events or changed the order", err, len(events))
	}
	h.checkTransitions(t, "CancelOrder", before, after)
	var moved []int
	for i, b := range before.Groups {
		if b.Status == GroupPromised && after.Groups[i].Status == GroupCancellationRequested {
			moved = append(moved, b.GroupNo)
		}
	}
	if err == nil {
		h.checkCancelEvents(t, events, moved, before, after)
	}
	if again, err2 := h.o.CancelOrder(reason, when); len(again) != 0 || !reflect.DeepEqual(after, h.o.Snapshot()) {
		t.Fatalf("CancelOrder repeated (err=%v) raised %d events or changed the order", err2, len(again))
	}
}

func (h *propOrderHarness) checkCancelEvents(t *rapid.T, events []shared.Event, moved []int, before, after Snapshot) {
	if len(events) == 0 {
		if len(moved) != 0 || !reflect.DeepEqual(before, after) {
			t.Fatalf("CancelOrder moved groups %v or changed the order without an event", moved)
		}
		return
	}
	ev, ok := events[0].(CustomerOrderCancelled)
	if len(events) != 1 || !ok || !reflect.DeepEqual(ev.GroupNos, moved) || after.Version != before.Version+1 || ev.AggregateVersion() != after.Version {
		t.Fatalf("CancelOrder events %+v do not list exactly the moved groups %v", events, moved)
	}
}

func (h *propOrderHarness) cancelUnkeepable(t *rapid.T) {
	g, when := h.groupNo(t), h.clock(t)
	reason := rapid.SampledFrom([]string{"late", "", "a\x01b"}).Draw(t, "reason")
	before := h.o.Snapshot()
	events, err := h.o.CancelUnkeepableGroup(g, reason, when)
	after := h.o.Snapshot()
	if err != nil && (len(events) != 0 || !reflect.DeepEqual(before, after)) {
		t.Fatalf("CancelUnkeepableGroup refused (%v) but raised events or changed the order", err)
	}
	if err == nil && (len(events) != 1 || after.Version != before.Version+1) {
		t.Fatalf("CancelUnkeepableGroup succeeded with %d events, version %d -> %d", len(events), before.Version, after.Version)
	}
	h.checkTransitions(t, "CancelUnkeepableGroup", before, after)
	if _, err2 := h.o.CancelUnkeepableGroup(g, reason, when); err2 == nil && err == nil {
		t.Fatalf("CancelUnkeepableGroup succeeded twice on group %d", g)
	}
}

// check holds after every step.
func (h *propOrderHarness) check(t *rapid.T) {
	snap := h.o.Snapshot()
	if snap.Version < h.last {
		t.Fatalf("version went down: %d -> %d", h.last, snap.Version)
	}
	h.last = snap.Version
	restored, err := Restore(snap)
	if err != nil {
		t.Fatalf("the order no longer restores from its own snapshot: %v\n%+v", err, snap)
	}
	if !reflect.DeepEqual(restored.Snapshot(), snap) {
		t.Fatalf("Restore(Snapshot()) is not the same order")
	}
	states := make([]GroupStatus, len(snap.Groups))
	for i, g := range snap.Groups {
		states[i] = g.Status
	}
	if want := propExpectedStatus(states); snap.Status != want {
		t.Fatalf("order status %s, the status table for groups %v says %s", snap.Status, states, want)
	}
	if !h.cancelled.IsZero() && !snap.CancelledAt.Equal(h.cancelled) {
		t.Fatalf("cancelledAt moved from %s to %s", h.cancelled, snap.CancelledAt)
	}
	h.cancelled = snap.CancelledAt
}

// propPlaced draws a placed order of 1 to 4 groups, one line each, ship-to or pickup.
func propPlaced(t *rapid.T) (*CustomerOrder, int) {
	n := rapid.IntRange(1, 4).Draw(t, "groups")
	in := NewOrder{ID: "order-1", ShopperID: "shopper-1"}
	if rapid.Bool().Draw(t, "pickup") {
		in.PickupPointID = "pp-1"
	} else {
		in.ShipTo = goodShipTo()
	}
	for i := 1; i <= n; i++ {
		in.Lines = append(in.Lines, OrderLine{LineNo: i, CatalogItemID: "sku-1", Quantity: 1})
		in.Groups = append(in.Groups, groupInput(i, "p-"+string(rune('0'+i)), i))
	}
	o, _, err := Place(in, t0)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}
	return o, n
}

// TestCustomerOrderCommandsProp: random commands against a placed order never break the group
// state graph, never mutate on refusal, bump the version by one, keep the persisted form
// restorable, and are idempotent when repeated.
func TestCustomerOrderCommandsProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		o, n := propPlaced(rt)
		h := &propOrderHarness{o: o, groups: n, last: o.Version()}
		rt.Repeat(map[string]func(*rapid.T){
			"lock": h.lock, "ship": h.ship, "deliver": h.deliver, "lose": h.lose, "returned": h.returned,
			"confirmCancelled": h.confirmCancelled, "refuseCancel": h.refuseCancel, "revise": h.revise,
			"cancelOrder": h.cancelOrder, "cancelUnkeepable": h.cancelUnkeepable, "": h.check,
		})
	})
}

// propExpectedStatus is the status table of ADR 0002 (A1, A23) written as predicates over the
// states of the counted (not CANCELLED) groups, independent of derive's counting.
func propExpectedStatus(states []GroupStatus) Status {
	var live []GroupStatus
	for _, s := range states {
		if s != GroupCancelled {
			live = append(live, s)
		}
	}
	has := func(set ...GroupStatus) bool {
		return slices.ContainsFunc(live, func(s GroupStatus) bool { return slices.Contains(set, s) })
	}
	every := func(set ...GroupStatus) bool {
		return !slices.ContainsFunc(live, func(s GroupStatus) bool { return !slices.Contains(set, s) })
	}
	switch {
	case len(live) == 0:
		return StatusCancelled
	case every(GroupDelivered):
		return StatusDelivered
	case has(GroupDelivered):
		return StatusPartiallyDelivered
	case every(GroupLost, GroupReturned) && has(GroupLost):
		return StatusLost
	case every(GroupLost, GroupReturned):
		return StatusReturned
	case every(GroupShipped, GroupLost, GroupReturned):
		return StatusShipped
	case has(GroupShipped, GroupLost, GroupReturned):
		return StatusPartiallyShipped
	case has(GroupLocked):
		return StatusInFulfillment
	}
	return StatusPlaced
}

// TestDeriveIsOrderIndependentProp: the order status is a function of the multiset of group
// states that matches the status table, and an order is CANCELLED exactly when every group is.
func TestDeriveIsOrderIndependentProp(t *testing.T) {
	all := []GroupStatus{GroupPromised, GroupLocked, GroupShipped, GroupDelivered, GroupLost, GroupReturned, GroupCancellationRequested, GroupCancelled}
	rapid.Check(t, func(rt *rapid.T) {
		states := rapid.SliceOfN(rapid.SampledFrom(all), 1, 8).Draw(rt, "states")
		groups := make([]GroupPromise, len(states))
		for i, s := range states {
			groups[i] = GroupPromise{GroupNo: i + 1, Status: s}
		}
		got := derive(groups)
		if !got.Valid() {
			rt.Fatalf("derive(%v) = %q, not a status", states, got)
		}
		shuffled := rapid.Permutation(groups).Draw(rt, "shuffled")
		if again := derive(shuffled); again != got {
			rt.Fatalf("derive depends on the order of the groups: %s vs %s", got, again)
		}
		if want := propExpectedStatus(states); got != want {
			rt.Fatalf("derive(%v) = %s, the status table says %s", states, got, want)
		}
		allCancelled := true
		for _, s := range states {
			allCancelled = allCancelled && s == GroupCancelled
		}
		if (got == StatusCancelled) != allCancelled {
			rt.Fatalf("derive(%v) = %s but allCancelled=%v", states, got, allCancelled)
		}
	})
}

// propLayout draws an order of nLines lines in nGroups groups: the first nGroups lines seed one group
// each, the others land in a random group, so every group has a line.
func propLayout(rt *rapid.T) NewOrder {
	nLines := rapid.IntRange(1, 10).Draw(rt, "lines")
	nGroups := rapid.IntRange(1, min(nLines, 5)).Draw(rt, "groups")
	in := NewOrder{ID: "order-1", ShopperID: "shopper-1", ShipTo: goodShipTo()}
	for g := 1; g <= nGroups; g++ {
		in.Groups = append(in.Groups, groupInput(g, "p-"+string(rune('0'+g))))
	}
	for l := 1; l <= nLines; l++ {
		in.Lines = append(in.Lines, OrderLine{LineNo: l, CatalogItemID: "sku-1", Quantity: rapid.IntRange(1, 1000).Draw(rt, "qty")})
		g := l - 1
		if l > nGroups {
			g = rapid.IntRange(0, nGroups-1).Draw(rt, "group")
		}
		in.Groups[g].LineNos = append(in.Groups[g].LineNos, l)
	}
	return in
}

// propCheckPlaced: CustomerOrderPlaced lists every line in exactly one group and the order restores
// from its snapshot to an identical order.
func propCheckPlaced(rt *rapid.T, in NewOrder, o *CustomerOrder, events []shared.Event) {
	placed, ok := events[0].(CustomerOrderPlaced)
	if len(events) != 1 || !ok {
		rt.Fatalf("Place raised %+v", events)
	}
	seen := map[int]int{}
	for _, g := range placed.Groups {
		for _, l := range g.Lines {
			seen[l.LineNo]++
		}
	}
	for l := 1; l <= len(in.Lines); l++ {
		if seen[l] != 1 {
			rt.Fatalf("line %d appears in %d groups of the event", l, seen[l])
		}
	}
	restored, err := Restore(o.Snapshot())
	if err != nil || !reflect.DeepEqual(restored.Snapshot(), o.Snapshot()) {
		rt.Fatalf("Restore(Snapshot()) = %v, identical=%v", err, err == nil && reflect.DeepEqual(restored.Snapshot(), o.Snapshot()))
	}
}

// TestPlaceRestoreRoundTripProp: any valid order places, every line lands in exactly one group,
// CustomerOrderPlaced lists the same lines, and the snapshot restores to an identical order.
// Taking a line out of its group is refused with ErrLineWithoutPromise.
func TestPlaceRestoreRoundTripProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		in := propLayout(rt)
		o, events, err := Place(in, t0)
		if err != nil {
			rt.Fatalf("Place(valid) = %v", err)
		}
		propCheckPlaced(rt, in, o, events)
		// drop one line from its group: the order has a line without a promise
		g := rapid.IntRange(0, len(in.Groups)-1).Draw(rt, "dropGroup")
		if len(in.Groups[g].LineNos) < 2 {
			return
		}
		in.Groups[g].LineNos = in.Groups[g].LineNos[:len(in.Groups[g].LineNos)-1]
		if _, _, err := Place(in, t0); !errors.Is(err, ErrLineWithoutPromise) {
			rt.Fatalf("Place with an unassigned line = %v, want ErrLineWithoutPromise", err)
		}
	})
}
