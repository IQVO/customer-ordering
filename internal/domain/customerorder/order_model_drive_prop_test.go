package customerorder

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"pgregory.net/rapid"
)

// The generators and the step loop of TestCustomerOrderModelProp (order_model_prop_test.go).

var (
	// coTrackingPool: valid package numbers, the 64-character boundary, and invalid ones.
	coTrackingPool = []string{"T1", "T2", "T3", "T4", "T1", "T2", strings.Repeat("L", 64), strings.Repeat("L", 65), "", " padded ", "x\x00y"}
	// coIDPool: valid ids including the 64-character boundary, and invalid ones.
	coIDPool = []string{"as-1", "as-2", "as-1", "fc-1", strings.Repeat("a", 64), strings.Repeat("a", 65), "", "bad id!", "-lead"}
	// coReasonPool: CancelOrder reasons, valid (incl. exactly MaxReason) and invalid.
	coReasonPool = []string{"changed my mind", "changed my mind", strings.Repeat("r", 200), strings.Repeat("r", 201), "", " padded ", "x\x00y"}
	// coFreeReasonPool: reasons from another context, cleaned by the aggregate.
	coFreeReasonPool = []string{"", "in transit", "late", "x\x00y", "  ", " spaced ", strings.Repeat("z", 250), "\x7fdel"}
)

func (h *coHarness) groupNo() int {
	return rapid.IntRange(0, len(h.m.groups)+1).Draw(h.t, "groupNo") // 0 and n+1 are unknown groups
}

// instant draws an instant: sometimes the zero time (always refused), sometimes in another
// zone or with nanoseconds below the stored microsecond.
func (h *coHarness) instant(label string) time.Time {
	if rapid.IntRange(0, 9).Draw(h.t, label+"Zero") == 0 {
		return time.Time{}
	}
	return h.clock(label)
}

// clock draws a never-zero instant (the "now" a clock port gives CancelOrder and
// CancelUnkeepableGroup, which the domain does not validate: PBT.md, Observations).
func (h *coHarness) clock(label string) time.Time {
	t := at(rapid.IntRange(0, 3000).Draw(h.t, label))
	if rapid.Bool().Draw(h.t, label+"Zone") {
		t = t.In(brt)
	}
	if rapid.IntRange(0, 3).Draw(h.t, label+"Nanos") == 0 {
		t = t.Add(time.Duration(rapid.IntRange(1, 999_999).Draw(h.t, label+"Ns")))
	}
	return t
}

// packageOf draws a package number for group no: mostly one the group announced.
func (h *coHarness) packageOf(no int) string {
	if g := h.m.group(no); g != nil && len(g.tracking) > 0 && rapid.IntRange(0, 3).Draw(h.t, "announced") > 0 {
		return rapid.SampledFrom(g.tracking).Draw(h.t, "tn")
	}
	return rapid.SampledFrom(coTrackingPool).Draw(h.t, "tn")
}

// trackingList draws the packages of a FulfillmentShipped: usually 0 to 3 from the pool
// (duplicates included), sometimes exactly MaxTrackingNumbers or one more distinct numbers.
func (h *coHarness) trackingList() []string {
	switch rapid.IntRange(0, 11).Draw(h.t, "tnsKind") {
	case 0:
		return coDistinct(MaxTrackingNumbers)
	case 1:
		return coDistinct(MaxTrackingNumbers + 1)
	}
	return rapid.SliceOfN(rapid.SampledFrom(coTrackingPool), 0, 3).Draw(h.t, "tns")
}

func coDistinct(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("N%02d", i)
	}
	return out
}

func (h *coHarness) drawLock() {
	h.lock(h.groupNo(), rapid.SampledFrom(coIDPool).Draw(h.t, "assignment"), rapid.SampledFrom(coIDPool).Draw(h.t, "node"), h.instant("lockedAt"))
}

func (h *coHarness) drawShip() { h.ship(h.groupNo(), h.trackingList(), h.instant("shippedAt")) }

func (h *coHarness) drawDeliver() {
	no := h.groupNo()
	h.deliver(no, h.packageOf(no), h.instant("deliveredAt"))
}

func (h *coHarness) drawLose() {
	no := h.groupNo()
	h.outcome("lose", no, h.packageOf(no), h.instant("lostAt"), GroupLost)
}

func (h *coHarness) drawReturned() {
	no := h.groupNo()
	h.outcome("returned", no, h.packageOf(no), h.instant("returnedAt"), GroupReturned)
}

// drawRevise draws a valid PromiseRevised for a promise of the order, then in half the draws
// breaks exactly one term (or names an unknown promise), so each refusal rule is reached on
// its own instead of the first broken term hiding the others.
func (h *coHarness) drawRevise() {
	g := rapid.SampledFrom(h.m.groups).Draw(h.t, "revised")
	earliest := h.clock("earliest")
	r := mdlRevision{
		promise: g.promise, no: g.revision + rapid.IntRange(-1, 2).Draw(h.t, "revisionStep"),
		earliest: earliest, latest: earliest.Add(time.Duration(rapid.IntRange(0, 500).Draw(h.t, "span")) * time.Minute),
		shipBy: h.clock("shipBy"),
		node:   rapid.SampledFrom([]string{"", "fc-2", "fc-3"}).Draw(h.t, "node"),
		zone:   rapid.SampledFrom([]string{"", "America/Chicago", "Etc/GMT+5"}).Draw(h.t, "zone"),
	}
	if r.no < 1 {
		r.no = 1
	}
	h.breakRevision(&r)
	h.revise(r)
}

func (h *coHarness) breakRevision(r *mdlRevision) {
	switch rapid.IntRange(0, 19).Draw(h.t, "revisionFault") {
	case 0:
		r.promise = "p-9"
	case 1:
		r.no = rapid.SampledFrom([]int{0, MaxNumber + 1}).Draw(h.t, "badRevision")
	case 2:
		r.no = MaxNumber // the ceiling itself is accepted
	case 3:
		r.earliest = time.Time{}
	case 4:
		r.latest = r.earliest.Add(-time.Minute)
	case 5:
		r.latest = r.earliest // an empty window is accepted
	case 6:
		r.shipBy = time.Time{}
	case 7:
		r.node = rapid.SampledFrom([]string{"bad id!", "-lead"}).Draw(h.t, "badNode")
	case 8:
		r.zone = rapid.SampledFrom([]string{"not a zone!", "9Zone", "/x"}).Draw(h.t, "badZone")
	case 9:
		r.latest = time.Time{}
	}
}

// repeat re-runs the previous command with the same arguments: an accepted command repeated
// is the documented no-op (or, for a lock on a group whose cancellation is requested, a
// recorded lock again), a refused one is refused again.
func (h *coHarness) repeat() {
	if h.last == nil {
		h.drawObserve()
		return
	}
	h.last()
}

func (h *coHarness) drawConfirm() { h.confirm(h.groupNo(), h.instant("cancelledAt")) }

func (h *coHarness) drawRefuse() {
	h.refuse(h.groupNo(), rapid.SampledFrom(coFreeReasonPool).Draw(h.t, "reason"), h.instant("refusedAt"))
}

func (h *coHarness) drawCancelOrder() {
	h.cancelOrder(rapid.SampledFrom(coReasonPool).Draw(h.t, "reason"), h.clock("now"))
}

func (h *coHarness) drawUnkeepable() {
	h.unkeepable(h.groupNo(), rapid.SampledFrom(coFreeReasonPool).Draw(h.t, "reason"), h.clock("now"))
}

func (h *coHarness) drawObserve() {
	no := h.groupNo()
	h.observe(h.packageOf(no), rapid.SampledFrom(coIDPool).Draw(h.t, "assignment"), rapid.SampledFrom([]string{"p-1", "p-2", "p-3", "p-9", ""}).Draw(h.t, "promise"))
}

// advance runs the next legal command of a live group, through the same checked commands.
func (h *coHarness) advance() {
	var live []*mdlGroup
	for _, g := range h.m.groups {
		if !g.terminal() && (g.state != GroupShipped || len(g.tracking) > 0) {
			live = append(live, g)
		}
	}
	if len(live) == 0 {
		h.drawObserve()
		return
	}
	g := rapid.SampledFrom(live).Draw(h.t, "advanceGroup")
	if g.state != GroupShipped && rapid.IntRange(0, 7).Draw(h.t, "advanceRevise") == 0 {
		h.advanceRevise(g)
		return
	}
	switch g.state {
	case GroupPromised:
		h.advancePromised(g)
	case GroupLocked:
		h.advanceLocked(g)
	case GroupCancellationRequested:
		h.advanceRequested(g)
	case GroupShipped:
		h.advanceShipped(g)
	}
}

// advanceRevise revises the group's promise to the next revision, or re-sends the stored one
// (the documented no-op for a revision no newer than the stored one).
func (h *coHarness) advanceRevise(g *mdlGroup) {
	no := g.revision + rapid.IntRange(0, 1).Draw(h.t, "nextRevision")
	if g.revision == 0 {
		no = 1
	}
	earliest := h.clock("earliest")
	h.revise(mdlRevision{promise: g.promise, no: no, earliest: earliest, latest: earliest.Add(time.Hour), shipBy: h.clock("shipBy"), node: "fc-2"})
}

func (h *coHarness) advancePromised(g *mdlGroup) {
	switch rapid.IntRange(0, 7).Draw(h.t, "promisedNext") {
	case 0:
		h.unkeepable(g.no, "late", h.clock("now"))
	case 1, 2:
		h.cancelOrder("changed my mind", h.clock("now"))
	case 3:
		h.deliver(g.no, rapid.SampledFrom([]string{"T1", "T2"}).Draw(h.t, "earlyTn"), h.clock("deliveredAt")) // early delivery (A21)
	default:
		h.lock(g.no, "as-"+string(rune('0'+g.no)), "fc-1", h.clock("lockedAt"))
	}
}

func (h *coHarness) advanceLocked(g *mdlGroup) {
	switch rapid.IntRange(0, 7).Draw(h.t, "lockedNext") {
	case 0:
		h.confirm(g.no, h.clock("cancelledAt"))
	case 1:
		h.deliver(g.no, rapid.SampledFrom([]string{"T1", "T2"}).Draw(h.t, "earlyTn"), h.clock("deliveredAt"))
	default:
		h.ship(g.no, h.nextTracking(g), h.clock("shippedAt"))
	}
}

// nextTracking: the packages to ship, half the time exactly the ones already reported
// delivered (the group is then DELIVERED at once, A21).
func (h *coHarness) nextTracking(g *mdlGroup) []string {
	if len(g.delivered) > 0 && rapid.Bool().Draw(h.t, "shipDelivered") {
		return append([]string{}, g.delivered...)
	}
	return rapid.SliceOfN(rapid.SampledFrom([]string{"T1", "T2", "T3"}), 1, 3).Draw(h.t, "nextTns")
}

func (h *coHarness) advanceRequested(g *mdlGroup) {
	switch rapid.IntRange(0, 3).Draw(h.t, "requestedNext") {
	case 3:
		h.lock(g.no, "as-"+string(rune('0'+g.no)), "fc-1", h.clock("lockedAt")) // the lock crossed the request (A3)
	case 0:
		h.refuse(g.no, rapid.SampledFrom(coFreeReasonPool).Draw(h.t, "reason"), h.clock("refusedAt"))
	case 1:
		h.confirm(g.no, h.clock("cancelledAt"))
	default:
		h.ship(g.no, h.nextTracking(g), h.clock("shippedAt"))
	}
}

func (h *coHarness) advanceShipped(g *mdlGroup) {
	tn := rapid.SampledFrom(g.tracking).Draw(h.t, "shippedTn")
	var open []string
	for _, t := range g.tracking {
		if !slices.Contains(g.delivered, t) {
			open = append(open, t)
		}
	}
	if len(open) > 0 && rapid.IntRange(0, 2).Draw(h.t, "openTn") > 0 {
		tn = rapid.SampledFrom(open).Draw(h.t, "open")
	}
	if len(g.delivered) > 0 && rapid.IntRange(0, 2).Draw(h.t, "deliveredTn") == 0 {
		// a package already delivered cannot be lost or returned
		to, cmd := GroupLost, "lose"
		if rapid.Bool().Draw(h.t, "deliveredReturned") {
			to, cmd = GroupReturned, "returned"
		}
		h.outcome(cmd, g.no, rapid.SampledFrom(g.delivered).Draw(h.t, "delivered"), h.clock("outcomeAt"), to)
		return
	}
	switch rapid.IntRange(0, 7).Draw(h.t, "shippedNext") {
	case 0:
		h.outcome("lose", g.no, tn, h.clock("lostAt"), GroupLost)
	case 1:
		h.outcome("returned", g.no, tn, h.clock("returnedAt"), GroupReturned)
	case 2:
		to, cmd := GroupLost, "lose"
		if rapid.Bool().Draw(h.t, "probeReturned") {
			to, cmd = GroupReturned, "returned"
		}
		h.outcome(cmd, g.no, "T9", h.clock("probeAt"), to) // a package the group never announced
	default:
		h.deliver(g.no, tn, h.clock("deliveredAt"))
	}
}

// runCustomerOrderModel places an order and runs 5 to 80 weighted steps, checking the
// invariant after each.
func runCustomerOrderModel(t *rapid.T, cov *modelCoverage) {
	h := newCoHarness(t, cov)
	actions := map[string]func(){
		"advance": h.advance, "lock": h.drawLock, "ship": h.drawShip, "deliver": h.drawDeliver, "lose": h.drawLose,
		"returned": h.drawReturned, "revise": h.drawRevise, "confirm": h.drawConfirm, "refuse": h.drawRefuse,
		"cancelOrder": h.drawCancelOrder, "unkeepable": h.drawUnkeepable, "observe": h.drawObserve, "repeat": h.repeat,
	}
	menu := []string{"advance", "advance", "advance", "advance", "advance", "repeat"}
	for name := range actions {
		if name != "advance" {
			menu = append(menu, name)
		}
		cov.declare(name)
	}
	slices.Sort(menu) // map order is random; the draw must be reproducible from the seed
	h.check()
	steps := rapid.IntRange(5, 80).Draw(t, "steps")
	for range steps {
		name := rapid.SampledFrom(menu).Draw(t, "action")
		actions[name]()
		cov.ran(name)
		h.check()
	}
}
