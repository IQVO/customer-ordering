package customerorder

import (
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// This file is the model-based test of the CustomerOrder aggregate (fleet standard, section 2).
// The model is a plain record per shipment group (state enum, the announced and delivered
// package lists, the promise terms, the lock and cancel facts) written from the command
// documentation of ADR 0002 (A3, A5, A8, A19, A21), never from the aggregate's code. Every
// command is fired with legal AND illegal arguments for the current state; the model predicts
// the outcome (accepted, documented no-op, or the documented error checked with errors.Is),
// and after every step the whole aggregate (every group, the derived status, the version,
// cancelledAt, the identity fields) must equal the model, so a refused command provably
// changes nothing. The invariant also checks Restore(Snapshot()) round trips.
//
// The harness is an explicit 5-80 step loop with a weighted menu instead of t.Repeat: the
// deep states (LOST, RETURNED, a group DELIVERED the moment it ships, a whole order LOST or
// RETURNED) need three or four specific commands in a row on one group, which uniform draws
// over eleven commands reach in too few of rapid's default 100 runs. The "advance" action runs
// the REAL next legal command of a live group through the same checked command methods.

// mdlGroup is the model of one shipment group.
type mdlGroup struct {
	no, revision                     int
	promise, witness, zone           string
	state                            GroupStatus
	earliest, latest, shipBy         time.Time
	assignment, node                 string
	lockedAt, shippedAt, deliveredAt time.Time
	tracking, delivered              []string
	outcome                          string
	lostAt, returnedAt               time.Time
	reason, refused                  string
	requestedAt, cancelledAt         time.Time
}

// mdlOrder is the model of the order: its groups, its version and when it became CANCELLED.
type mdlOrder struct {
	pickup      bool
	groups      []*mdlGroup
	version     int64
	cancelledAt time.Time
}

// mdlVerdict is the model's prediction for one command.
type mdlVerdict struct {
	label  string // outcome name, counted by the coverage twin
	err    error  // the documented error, nil when the command is accepted
	change bool   // the command changes the order (and raises the version by one)
}

var (
	mdlIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	mdlZonePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9/_+-]{0,63}$`)
)

// mdlID: an aggregate id is 1 to 64 of A-Z a-z 0-9 . _ : -, starting with a letter or digit.
func mdlID(s string) bool { return mdlIDPattern.MatchString(s) }

// mdlZone: an IANA zone name shape, 1 to 64 of A-Z a-z 0-9 / _ + -, starting with a letter.
func mdlZone(s string) bool { return mdlZonePattern.MatchString(s) }

// mdlText: trimmed, non-empty, at most limit characters, no C0 control character or DEL.
func mdlText(s string, limit int) bool {
	if s == "" || s != strings.TrimSpace(s) || len([]rune(s)) > limit {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// mdlClean is the documented reason clean-up: drop control characters, trim, keep at most
// MaxReason characters.
func mdlClean(s string) string {
	var kept []rune
	for _, r := range s {
		if r >= 0x20 && r != 0x7f {
			kept = append(kept, r)
		}
	}
	out := []rune(strings.TrimSpace(string(kept)))
	if len(out) > MaxReason {
		out = out[:MaxReason]
	}
	return strings.TrimSpace(string(out))
}

// mdlAt is the stored form of an instant: UTC, whole microseconds (ADR 0002, A17).
func mdlAt(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	u := t.UTC()
	return u.Add(-time.Duration(u.Nanosecond() % 1000))
}

func mdlUniq(list []string) []string {
	out := []string{}
	for _, s := range list {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (g *mdlGroup) terminal() bool {
	return g.state == GroupDelivered || g.state == GroupLost || g.state == GroupReturned || g.state == GroupCancelled
}

func (g *mdlGroup) shippedOrClosed() bool {
	return g.state == GroupDelivered || g.state == GroupLost || g.state == GroupReturned
}

// settle: a SHIPPED group whose every announced package was reported delivered is DELIVERED (A21).
func (g *mdlGroup) settle() {
	if g.state != GroupShipped || len(g.tracking) == 0 {
		return
	}
	for _, tn := range g.tracking {
		if !slices.Contains(g.delivered, tn) {
			return
		}
	}
	g.state = GroupDelivered
}

// view is the GroupPromise the aggregate must report for this group.
func (g *mdlGroup) view() GroupPromise {
	return GroupPromise{
		GroupNo: g.no, PromiseID: g.promise, Tier: TierNextDay, WitnessNodeID: g.witness, ShipBy: g.shipBy,
		DeliverByEarliest: g.earliest, DeliverByLatest: g.latest, TimeZone: g.zone, LineNos: []int{g.no}, Status: g.state,
		RevisionNo: g.revision, AssignmentID: g.assignment, NodeID: g.node, LockedAt: g.lockedAt, ShippedAt: g.shippedAt,
		TrackingNumbers: append([]string{}, g.tracking...), DeliveredTrackingNumbers: append([]string{}, g.delivered...),
		DeliveredAt: g.deliveredAt, OutcomeTrackingNumber: g.outcome, LostAt: g.lostAt, ReturnedAt: g.returnedAt,
		CancelReason: g.reason, CancelRequestedAt: g.requestedAt, CancelledAt: g.cancelledAt, CancelRefusedReason: g.refused,
	}
}

func (m *mdlOrder) states() []GroupStatus {
	out := make([]GroupStatus, len(m.groups))
	for i, g := range m.groups {
		out[i] = g.state
	}
	return out
}

// status is the documented status table (propExpectedStatus, ADR 0002 A1/A23) over the model.
func (m *mdlOrder) status() Status { return propExpectedStatus(m.states()) }

// stampCancelled records the instant the order became CANCELLED, once.
func (m *mdlOrder) stampCancelled(at time.Time) {
	if m.status() == StatusCancelled && m.cancelledAt.IsZero() {
		m.cancelledAt = at
	}
}

func (m *mdlOrder) group(no int) *mdlGroup {
	for _, g := range m.groups {
		if g.no == no {
			return g
		}
	}
	return nil
}

func (m *mdlOrder) byPromise(id string) *mdlGroup {
	for _, g := range m.groups {
		if g.promise == id {
			return g
		}
	}
	return nil
}

// coHarness drives one order and its model.
type coHarness struct {
	t   *rapid.T
	o   *CustomerOrder
	m   *mdlOrder
	cov *modelCoverage
	// last re-runs the previous command with the same arguments (the "repeat" action).
	last func()
}

// newCoHarness places an order of 1 to 3 groups (one line each, ship-to or pickup) and checks
// CustomerOrderPlaced against the model.
func newCoHarness(t *rapid.T, cov *modelCoverage) *coHarness {
	n := rapid.IntRange(1, 3).Draw(t, "groups")
	m := &mdlOrder{pickup: rapid.Bool().Draw(t, "pickup"), version: 1}
	in := NewOrder{ID: "order-1", ShopperID: "shopper-1"}
	if m.pickup {
		in.PickupPointID = "pp-1"
	} else {
		in.ShipTo = goodShipTo()
	}
	var placed []PlacedGroup
	for i := 1; i <= n; i++ {
		promise := "p-" + string(rune('0'+i))
		in.Lines = append(in.Lines, OrderLine{LineNo: i, CatalogItemID: "sku-1", Quantity: 1})
		in.Groups = append(in.Groups, groupInput(i, promise, i))
		m.groups = append(m.groups, &mdlGroup{
			no: i, promise: promise, witness: "fc-aus-1", state: GroupPromised, shipBy: at(600), earliest: at(1200), latest: at(1500),
			tracking: []string{}, delivered: []string{},
		})
		placed = append(placed, PlacedGroup{
			GroupNo: i, PromiseID: promise, Tier: TierNextDay, WitnessNodeID: "fc-aus-1", ShipBy: at(600),
			DeliverByEarliest: at(1200), DeliverByLatest: at(1500), Lines: []OrderLine{{LineNo: i, CatalogItemID: "sku-1", Quantity: 1}},
		})
	}
	o, events, err := Place(in, t0)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}
	want := CustomerOrderPlaced{
		Header: shared.Header{Version: 1, At: t0}, OrderID: "order-1", ShopperID: "shopper-1", PickupPointID: in.PickupPointID,
		DestinationPostalPrefix: "787", PlacedAt: t0, Groups: placed,
	}
	if !reflect.DeepEqual(events, []shared.Event{want}) {
		t.Fatalf("Place raised %+v, the model expects %+v", events, want)
	}
	return &coHarness{t: t, o: o, m: m, cov: cov}
}

// expect compares the command's error with the model's verdict and, when the command is
// accepted with a change, applies the model update and raises the model version.
func (h *coHarness) expect(cmd string, got error, v mdlVerdict, apply func()) {
	h.cov.hit(cmd + ":" + v.label)
	switch {
	case v.err != nil && !errors.Is(got, v.err):
		h.t.Fatalf("%s: got %v, the model expects %v (%s)", cmd, got, v.err, v.label)
	case v.err == nil && got != nil:
		h.t.Fatalf("%s: got %v, the model expects success (%s)", cmd, got, v.label)
	case v.err == nil && v.change:
		apply()
		h.m.version++
	}
}

var (
	mdlOK          = mdlVerdict{label: "ok", change: true}
	mdlNoop        = mdlVerdict{label: "noop"}
	mdlInvalid     = mdlVerdict{label: "invalid", err: shared.ErrValidation}
	mdlUnknown     = mdlVerdict{label: "unknown", err: ErrUnknownGroup}
	mdlIllegal     = mdlVerdict{label: "illegal", err: shared.ErrIllegalTransition}
	mdlRegression  = mdlVerdict{label: "regression", err: ErrStatusRegression}
	mdlUnannounced = mdlVerdict{label: "unannounced", err: ErrUnknownGroup}
)

// --- the commands: predict, run, compare -----------------------------------------------

func predictLock(g *mdlGroup, valid bool) mdlVerdict {
	switch {
	case !valid:
		return mdlInvalid
	case g == nil:
		return mdlUnknown
	case g.state == GroupLocked:
		return mdlNoop
	case g.shippedOrClosed() || g.state == GroupShipped:
		return mdlRegression
	case g.state == GroupCancelled:
		return mdlIllegal
	case g.state == GroupCancellationRequested:
		// A3: the lock is recorded, the state stays; the version moves on every repeat (PBT.md).
		return mdlVerdict{label: "recorded", change: true}
	}
	return mdlOK
}

func (h *coHarness) lock(no int, assignment, node string, when time.Time) {
	h.last = func() { h.lock(no, assignment, node, when) }
	g := h.m.group(no)
	v := predictLock(g, mdlID(assignment) && mdlID(node) && !when.IsZero())
	err := h.o.MarkInFulfillment(no, assignment, node, when)
	h.expect("lock", err, v, func() {
		if g.state == GroupPromised {
			g.state = GroupLocked
		}
		g.assignment, g.node, g.lockedAt = assignment, node, mdlAt(when)
	})
}

func predictShip(g *mdlGroup, tns []string, when time.Time) mdlVerdict {
	valid := !when.IsZero() && len(mdlUniq(tns)) <= MaxTrackingNumbers
	for _, tn := range tns {
		valid = valid && mdlText(tn, MaxTrackingNumberLen)
	}
	switch {
	case !valid:
		return mdlInvalid
	case g == nil:
		return mdlUnknown
	case g.state == GroupShipped:
		return mdlNoop
	case g.shippedOrClosed():
		return mdlRegression
	case g.state == GroupCancelled:
		return mdlIllegal
	}
	return mdlOK
}

func (h *coHarness) ship(no int, tns []string, when time.Time) {
	h.last = func() { h.ship(no, tns, when) }
	g := h.m.group(no)
	v := predictShip(g, tns, when)
	err := h.o.MarkGroupShipped(no, tns, when)
	h.expect("ship", err, v, func() {
		g.state, g.tracking, g.shippedAt = GroupShipped, mdlUniq(tns), mdlAt(when)
		g.settle()
		if g.state == GroupDelivered {
			h.cov.hit("ship:settled")
		}
	})
}

func predictDeliver(g *mdlGroup, tn string, when time.Time) mdlVerdict {
	switch {
	case !mdlText(tn, MaxTrackingNumberLen) || when.IsZero():
		return mdlInvalid
	case g == nil:
		return mdlUnknown
	case g.state == GroupCancelled || g.state == GroupLost || g.state == GroupReturned:
		return mdlIllegal
	case slices.Contains(g.delivered, tn) || len(g.delivered) >= MaxTrackingNumbers:
		return mdlNoop
	}
	return mdlOK
}

func (h *coHarness) deliver(no int, tn string, when time.Time) {
	h.last = func() { h.deliver(no, tn, when) }
	g := h.m.group(no)
	v := predictDeliver(g, tn, when)
	err := h.o.MarkGroupDelivered(no, tn, when)
	h.expect("deliver", err, v, func() {
		g.delivered = append(g.delivered, tn)
		if mdlAt(when).After(g.deliveredAt) {
			g.deliveredAt = mdlAt(when)
		}
		g.settle()
	})
}

// mdlRevision is the drawn PromiseRevised.
type mdlRevision struct {
	promise                  string
	no                       int
	earliest, latest, shipBy time.Time
	node, zone               string
}

func (r mdlRevision) valid() bool {
	terms := r.no >= 1 && r.no <= MaxNumber && !r.earliest.IsZero() && !r.latest.IsZero() && !r.latest.Before(r.earliest) && !r.shipBy.IsZero()
	return terms && (r.node == "" || mdlID(r.node)) && (r.zone == "" || mdlZone(r.zone))
}

func predictRevise(g *mdlGroup, r mdlRevision) mdlVerdict {
	switch {
	case g == nil:
		return mdlUnknown // the promise lookup comes first
	case !r.valid():
		return mdlInvalid
	case g.terminal():
		return mdlIllegal
	case r.no <= g.revision:
		return mdlNoop
	}
	return mdlOK
}

func (h *coHarness) revise(r mdlRevision) {
	h.last = func() { h.revise(r) }
	g := h.m.byPromise(r.promise)
	v := predictRevise(g, r)
	err := h.o.UpdateGroupPromise(r.promise, r.no, r.earliest, r.latest, r.shipBy, r.node, r.zone)
	h.expect("revise", err, v, func() {
		g.revision, g.earliest, g.latest, g.shipBy = r.no, mdlAt(r.earliest), mdlAt(r.latest), mdlAt(r.shipBy)
		if r.node != "" {
			g.witness = r.node
		}
		if r.zone != "" {
			g.zone = r.zone
		}
	})
}

func predictOutcome(g *mdlGroup, to GroupStatus, tn string, when time.Time) mdlVerdict {
	switch {
	case !mdlText(tn, MaxTrackingNumberLen) || when.IsZero():
		return mdlInvalid
	case g == nil:
		return mdlUnknown
	case g.state == to:
		return mdlNoop
	case g.state != GroupShipped:
		return mdlIllegal
	case !slices.Contains(g.tracking, tn):
		return mdlUnannounced
	case slices.Contains(g.delivered, tn):
		return mdlVerdict{label: "delivered", err: shared.ErrIllegalTransition}
	}
	return mdlOK
}

func (h *coHarness) outcome(cmd string, no int, tn string, when time.Time, to GroupStatus) {
	h.last = func() { h.outcome(cmd, no, tn, when, to) }
	g := h.m.group(no)
	v := predictOutcome(g, to, tn, when)
	var err error
	if to == GroupLost {
		err = h.o.MarkGroupLost(no, tn, when)
	} else {
		err = h.o.MarkGroupReturned(no, tn, when)
	}
	h.expect(cmd, err, v, func() {
		g.state, g.outcome = to, tn
		if to == GroupLost {
			g.lostAt = mdlAt(when)
		} else {
			g.returnedAt = mdlAt(when)
		}
	})
}

func predictConfirm(g *mdlGroup, when time.Time) mdlVerdict {
	switch {
	case when.IsZero():
		return mdlInvalid
	case g == nil:
		return mdlUnknown
	case g.state == GroupCancelled:
		return mdlNoop
	case g.state == GroupShipped || g.shippedOrClosed():
		return mdlRegression
	}
	return mdlOK
}

func (h *coHarness) confirm(no int, when time.Time) {
	h.last = func() { h.confirm(no, when) }
	g := h.m.group(no)
	v := predictConfirm(g, when)
	err := h.o.ConfirmGroupCancelled(no, when)
	h.expect("confirm", err, v, func() {
		g.state, g.cancelledAt = GroupCancelled, mdlAt(when)
		h.m.stampCancelled(mdlAt(when))
	})
}

func predictRefuse(g *mdlGroup, reason string, when time.Time) mdlVerdict {
	switch {
	case when.IsZero():
		return mdlInvalid
	case g == nil:
		return mdlUnknown
	case g.state == GroupPromised || g.state == GroupCancelled:
		return mdlIllegal
	case g.state == GroupCancellationRequested:
		return mdlOK
	case g.refused == reason:
		return mdlNoop
	}
	return mdlVerdict{label: "recorded", change: true} // only the reason is recorded
}

func (h *coHarness) refuse(no int, raw string, when time.Time) {
	h.last = func() { h.refuse(no, raw, when) }
	g := h.m.group(no)
	reason := mdlClean(raw)
	if reason == "" {
		reason = "REFUSED"
	}
	v := predictRefuse(g, reason, when)
	err := h.o.RefuseGroupCancellation(no, raw, when)
	h.expect("refuse", err, v, func() {
		g.refused = reason
		if g.state == GroupCancellationRequested {
			g.state = GroupLocked
		}
	})
}

// --- the two commands that raise CustomerOrderCancelled ------------------------------------

func (h *coHarness) predictCancelOrder(reason string) (mdlVerdict, []int) {
	if !mdlText(reason, MaxReason) {
		return mdlInvalid, nil
	}
	if s := h.m.status(); s == StatusDelivered || s == StatusLost || s == StatusReturned {
		return mdlRegression, nil
	}
	var moved []int
	repeat := false
	for _, g := range h.m.groups {
		switch g.state {
		case GroupPromised:
			moved = append(moved, g.no)
		case GroupCancellationRequested, GroupCancelled:
			repeat = true
		}
	}
	switch {
	case len(moved) > 0:
		return mdlOK, moved
	case repeat:
		return mdlVerdict{label: "repeat"}, nil
	}
	return mdlVerdict{label: "afterlock", err: ErrCancelAfterLock}, nil
}

func (h *coHarness) cancelOrder(reason string, now time.Time) {
	h.last = func() { h.cancelOrder(reason, now) }
	v, moved := h.predictCancelOrder(reason)
	events, err := h.o.CancelOrder(reason, now)
	h.expect("cancelOrder", err, v, func() {
		for _, no := range moved {
			g := h.m.group(no)
			g.state, g.reason, g.requestedAt = GroupCancellationRequested, reason, mdlAt(now)
		}
	})
	h.checkCancelEvents("CancelOrder", events, v, reason, now, moved)
}

func (h *coHarness) unkeepable(no int, reason string, now time.Time) {
	h.last = func() { h.unkeepable(no, reason, now) }
	g := h.m.group(no)
	v := mdlOK
	switch {
	case g == nil:
		v = mdlUnknown
	case g.state != GroupPromised:
		v = mdlIllegal
	}
	clean := mdlClean(UnkeepableReasonPrefix + reason)
	events, err := h.o.CancelUnkeepableGroup(no, reason, now)
	h.expect("unkeepable", err, v, func() {
		g.state, g.reason, g.requestedAt, g.cancelledAt = GroupCancelled, clean, mdlAt(now), mdlAt(now)
		h.m.stampCancelled(mdlAt(now))
	})
	h.checkCancelEvents("CancelUnkeepableGroup", events, v, clean, now, []int{no})
}

// checkCancelEvents: an accepted change raises exactly one CustomerOrderCancelled carrying the
// new version, the instant, the reason and exactly the groups it moved; anything else raises nothing.
func (h *coHarness) checkCancelEvents(cmd string, events []shared.Event, v mdlVerdict, reason string, now time.Time, groups []int) {
	var want []shared.Event
	if v.err == nil && v.change {
		at := mdlAt(now)
		want = []shared.Event{CustomerOrderCancelled{
			Header: shared.Header{Version: h.m.version, At: at}, OrderID: "order-1", Reason: reason, CancelledAt: at, GroupNos: groups,
		}}
	}
	if !reflect.DeepEqual(events, want) {
		h.t.Fatalf("%s raised %+v, the model expects %+v", cmd, events, want)
	}
}

// --- observe and the invariant --------------------------------------------------------------

// observe asks the three lookups the consumers use and compares them with the model: the
// first group that announced the package, that is locked under the assignment, that holds
// the promise.
func (h *coHarness) observe(tn, assignment, promise string) {
	var wantTN, wantAs, wantP int
	for _, g := range slices.Backward(h.m.groups) {
		if slices.Contains(g.tracking, tn) {
			wantTN = g.no
		}
		if g.assignment != "" && g.assignment == assignment {
			wantAs = g.no
		}
		if g.promise == promise {
			wantP = g.no
		}
	}
	gotTN, okTN := h.o.GroupNoByTrackingNumber(tn)
	gotAs, okAs := h.o.GroupNoByAssignment(assignment)
	gotP, okP := h.o.GroupNoByPromise(promise)
	got := [6]any{gotTN, okTN, gotAs, okAs, gotP, okP}
	if want := [6]any{wantTN, wantTN != 0, wantAs, wantAs != 0, wantP, wantP != 0}; got != want {
		h.t.Fatalf("lookups (%q, %q, %q) = %v, the model expects %v", tn, assignment, promise, got, want)
	}
}

// coIdentity is what no command may change.
type coIdentity struct {
	ID                        ID
	Shopper, Kind, Point, Pfx string
	PlacedAt                  time.Time
	Lines                     []OrderLine
}

func (h *coHarness) wantIdentity() coIdentity {
	lines := make([]OrderLine, len(h.m.groups))
	for i := range lines {
		lines[i] = OrderLine{LineNo: i + 1, CatalogItemID: "sku-1", Quantity: 1}
	}
	id := coIdentity{ID: "order-1", Shopper: "shopper-1", Kind: "SHIP_TO", Pfx: "787", PlacedAt: t0, Lines: lines}
	if h.m.pickup {
		id.Kind, id.Point = "PICKUP_POINT", "pp-1"
	}
	return id
}

func (h *coHarness) check() {
	o := h.o
	want := make([]GroupPromise, len(h.m.groups))
	for i, g := range h.m.groups {
		want[i] = g.view()
	}
	if got := o.Groups(); !reflect.DeepEqual(got, want) {
		h.t.Fatalf("groups\n got %+v\nwant %+v", got, want)
	}
	if o.Status() != h.m.status() || o.Version() != h.m.version || !o.CancelledAt().Equal(h.m.cancelledAt) || o.CancelledAt().IsZero() != h.m.cancelledAt.IsZero() {
		h.t.Fatalf("status %s v%d cancelledAt %s, the model expects %s v%d %s", o.Status(), o.Version(), o.CancelledAt(), h.m.status(), h.m.version, h.m.cancelledAt)
	}
	got := coIdentity{o.ID(), o.ShopperID(), o.DestinationKind(), o.PickupPointID(), o.DestinationPostalPrefix(), o.PlacedAt(), o.Lines()}
	if want := h.wantIdentity(); !reflect.DeepEqual(got, want) {
		h.t.Fatalf("identity %+v, the model expects %+v", got, want)
	}
	h.checkRestore()
	h.cov.reach("order:" + string(h.m.status()))
	for _, g := range h.m.groups {
		h.cov.reach("group:" + string(g.state))
	}
}

// checkRestore: the persisted form always restores, to the same order, loaded at its version.
func (h *coHarness) checkRestore() {
	snap := h.o.Snapshot()
	back, err := Restore(snap)
	if err != nil {
		h.t.Fatalf("the order no longer restores from its own snapshot: %v\n%+v", err, snap)
	}
	if !reflect.DeepEqual(back.Snapshot(), snap) || back.LoadedVersion() != snap.Version {
		h.t.Fatalf("Restore(Snapshot()) is not the same order (loaded %d, version %d)", back.LoadedVersion(), snap.Version)
	}
}

// TestCustomerOrderModelProp is the model-based test of the CustomerOrder aggregate.
func TestCustomerOrderModelProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) { runCustomerOrderModel(rt, nil) })
}

// TestCustomerOrderModelPropCoverage asserts the generators of TestCustomerOrderModelProp
// reach every group state, every order status and every documented outcome of every command.
// It pools three rapid runs into one counter: the rarest outcomes (a group DELIVERED the
// moment it ships, a lost package that was already delivered) need a specific four-command
// sequence on one group.
func TestCustomerOrderModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		rapid.Check(t, func(rt *rapid.T) { runCustomerOrderModel(rt, cov) })
	}
	states := []string{
		"group:LOCKED", "group:SHIPPED", "group:DELIVERED", "group:LOST", "group:RETURNED", "group:CANCELLATION_REQUESTED", "group:CANCELLED",
		"order:IN_FULFILLMENT", "order:PARTIALLY_SHIPPED", "order:SHIPPED", "order:PARTIALLY_DELIVERED", "order:DELIVERED",
		"order:LOST", "order:RETURNED", "order:CANCELLED",
	}
	cov.require(t, states, coRequiredOutcomes...)
}

var coRequiredOutcomes = []string{
	"lock:ok", "lock:noop", "lock:recorded", "lock:regression", "lock:illegal", "lock:invalid", "lock:unknown",
	"ship:ok", "ship:settled", "ship:noop", "ship:regression", "ship:illegal", "ship:invalid", "ship:unknown",
	"deliver:ok", "deliver:noop", "deliver:illegal", "deliver:invalid", "deliver:unknown",
	"lose:ok", "lose:noop", "lose:illegal", "lose:invalid", "lose:unknown", "lose:unannounced", "lose:delivered",
	"returned:ok", "returned:noop", "returned:illegal", "returned:unannounced",
	"revise:ok", "revise:noop", "revise:illegal", "revise:invalid", "revise:unknown",
	"confirm:ok", "confirm:noop", "confirm:regression", "confirm:invalid", "confirm:unknown",
	"refuse:ok", "refuse:recorded", "refuse:noop", "refuse:illegal", "refuse:invalid", "refuse:unknown",
	"cancelOrder:ok", "cancelOrder:repeat", "cancelOrder:afterlock", "cancelOrder:regression", "cancelOrder:invalid",
	"unkeepable:ok", "unkeepable:illegal", "unkeepable:unknown",
}
