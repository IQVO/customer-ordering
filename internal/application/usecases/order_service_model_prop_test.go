package usecases_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/adapters/outbound/memory"
	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
	"github.com/claudioed/customer-ordering/internal/application/views"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/notice"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
	"github.com/claudioed/customer-ordering/internal/domain/shopper"
)

// This file is the application-layer model test of the order service (fleet standard, section
// 2.8): the checkout (PlaceOrder), the shopper's cancellation (CancelOrder), the order-sourcing
// and delivery-promise consumers that move a group (lock, ship, cancel confirmed/refused,
// promise unkeepable), a notification-policy publish and a redelivered CloudEvent, all over the
// in-memory adapters in one store. The model is a map orderId -> shopper + group states and
// the policy in force. After every step the stored orders must equal the model (GetOrder), and
// the events appended to the outbox since the previous step, encoded by the real Kafka encoder
// and decoded as CloudEvents 1.0, must be exactly the ones the model predicts: type, subject,
// and the payload fields that carry the decision (groups, groupNos, reason, family, notifier,
// policyVersion). The idempotency rules checked: the Idempotency-Key derives the orderId (A13),
// so a checkout replayed under the same key returns the stored order and publishes nothing, the
// same key from another shopper is a concurrent update, and a redelivered consumed event (same
// CloudEvents id) is absorbed by the inbox claim.

// svcOrder is the model of one stored order.
type svcOrder struct {
	shopper string
	groups  []customerorder.GroupStatus
	reasons []string // CancelReason per group
	refused []string // CancelRefusedReason per group
}

// svcEvent is one published CloudEvent as the model predicts it.
type svcEvent struct {
	Type, Subject string
	Detail        string
}

type svcHarness struct {
	t        *rapid.T
	ctx      context.Context
	store    *memory.Store
	gw       *memory.PromiseGateway
	clock    *memory.Clock
	deps     usecases.Deps
	orders   map[string]*svcOrder
	policy   map[notice.Family]notice.Notifier
	version  int
	expected []svcEvent
	seen     int // outbox events already compared
	seq      int
	last     func() error // the last consumed event, for "redeliver"
	cov      svcCoverage
}

// svcCoverage counts the outcomes the service model reached (nil counts nothing).
type svcCoverage map[string]int

func (c svcCoverage) hit(s string) {
	if c != nil {
		c[s]++
	}
}

var svcKeys = []string{"order-0", "order-1", "order-2"}

func newSvcHarness(t *rapid.T, cov svcCoverage) *svcHarness {
	clock := memory.NewClock(t0)
	s := memory.NewStore(clock)
	h := &svcHarness{
		t: t, ctx: context.Background(), store: s, gw: memory.NewPromiseGateway(), clock: clock,
		orders: map[string]*svcOrder{}, policy: map[notice.Family]notice.Notifier{}, cov: cov,
	}
	for _, f := range notice.Families {
		h.policy[f] = notice.NotifierNobody
	}
	h.deps = usecases.Deps{
		Orders: s.Orders(), Shoppers: s.Shoppers(), Tracking: s.Tracking(), Policies: s.Policies(), Inbox: s.Inbox(),
		Outbox: s.Outbox(), UoW: s.UnitOfWork(), Promises: h.gw, Clock: clock, IDs: &memory.SequentialIDs{},
	}
	for _, id := range []string{"shopper-1", "shopper-2"} {
		sh, err := shopper.Register(shopper.NewShopper{ID: shopper.ID(id), Email: id + "@example.com"}, t0)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Shoppers().Save(h.ctx, sh); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// expectErr compares an error with the model's prediction.
func (h *svcHarness) expectErr(cmd string, got, want error) {
	switch {
	case want != nil && !errors.Is(got, want):
		h.t.Fatalf("%s: got %v, the model expects %v", cmd, got, want)
	case want == nil && got != nil:
		h.t.Fatalf("%s: got %v, the model expects success", cmd, got)
	}
}

func (h *svcHarness) drawOrder() string {
	return rapid.SampledFrom(append([]string{"order-9"}, svcKeys...)).Draw(h.t, "order")
}

// place checks out under an Idempotency-Key from a small pool, so keys repeat.
func (h *svcHarness) place() {
	id := rapid.SampledFrom(svcKeys).Draw(h.t, "key")
	shopperID := rapid.SampledFrom([]string{"shopper-1", "shopper-1", "shopper-1", "shopper-2", "shopper-9"}).Draw(h.t, "shopper")
	groups := rapid.IntRange(1, 2).Draw(h.t, "groups")
	in := usecases.PlaceOrderInput{OrderID: customerorder.ID(id), ShopperID: shopperID, ShipTo: address()}
	for g := 1; g <= groups; g++ {
		offer := fmt.Sprintf("offer-%d", g)
		h.gw.Terms[offer] = terms(fmt.Sprintf("p-%s-%d", id, g), "fc-aus-1")
		in.Lines = append(in.Lines, customerorder.OrderLine{LineNo: g, CatalogItemID: "sku-1", Quantity: 1})
		in.Groups = append(in.Groups, usecases.CheckoutGroup{GroupNo: g, OfferID: offer, LineNos: []int{g}})
	}
	broken := rapid.IntRange(0, 5).Draw(h.t, "broken") == 0
	if broken {
		in.Lines[0].Quantity = 0
	}
	v, err := usecases.PlaceOrder{Deps: h.deps}.Execute(h.ctx, in)
	stored, exists := h.orders[id]
	switch {
	case exists && stored.shopper == shopperID:
		h.cov.hit("place:replay") // the same key: the stored order, nothing published
		h.expectErr("PlaceOrder replay", err, nil)
		if got := h.view(id); !reflect.DeepEqual(v, got) {
			h.t.Fatalf("a replayed checkout returned %+v, the stored order is %+v", v, got)
		}
	case exists:
		h.cov.hit("place:otherShopper")
		h.expectErr("PlaceOrder other shopper", err, ports.ErrConcurrentUpdate)
	case broken || shopperID == "shopper-9":
		h.cov.hit("place:invalid")
		h.expectErr("PlaceOrder invalid", err, shared.ErrValidation)
	default:
		h.cov.hit("place:ok")
		h.expectErr("PlaceOrder", err, nil)
		o := &svcOrder{shopper: shopperID}
		for range groups {
			o.groups, o.reasons, o.refused = append(o.groups, customerorder.GroupPromised), append(o.reasons, ""), append(o.refused, "")
		}
		h.orders[id] = o
		h.expected = append(h.expected, svcEvent{"com.retailnetwork.commerce.customer-ordering.customerorder.CustomerOrderPlaced", id, fmt.Sprintf("groups=%d", groups)})
	}
}

// cancel is the shopper's cancellation request (A3).
func (h *svcHarness) cancel() {
	id := h.drawOrder()
	reason := rapid.SampledFrom([]string{"changed my mind", "changed my mind", "", " padded "}).Draw(h.t, "reason")
	_, err := usecases.CancelOrder{Deps: h.deps}.Execute(h.ctx, usecases.CancelOrderInput{OrderID: customerorder.ID(id), Reason: reason})
	o := h.orders[id]
	switch {
	case o == nil:
		h.cov.hit("cancel:unknown")
		h.expectErr("CancelOrder unknown", err, ports.ErrNotFound)
		return
	case reason != "changed my mind":
		h.cov.hit("cancel:invalid")
		h.expectErr("CancelOrder invalid", err, shared.ErrValidation)
		return
	}
	var moved []int
	for i, s := range o.groups {
		if s == customerorder.GroupPromised {
			o.groups[i], o.reasons[i] = customerorder.GroupCancellationRequested, reason
			moved = append(moved, i+1)
		}
	}
	switch {
	case len(moved) > 0:
		h.cov.hit("cancel:ok")
		h.expectErr("CancelOrder", err, nil)
		h.expected = append(h.expected, svcEvent{"com.retailnetwork.commerce.customer-ordering.customerorder.CustomerOrderCancelled", id, fmt.Sprintf("groupNos=%v reason=%s", moved, reason)})
	case slices.ContainsFunc(o.groups, func(s customerorder.GroupStatus) bool {
		return s == customerorder.GroupCancellationRequested || s == customerorder.GroupCancelled
	}):
		h.cov.hit("cancel:repeat")
		h.expectErr("CancelOrder repeat", err, nil)
	default:
		h.cov.hit("cancel:afterLock")
		h.expectErr("CancelOrder after lock", err, customerorder.ErrCancelAfterLock)
	}
}

// consume runs one consumed event under a fresh CloudEvents id; consumers return nil for every
// skipped (unknown order, regression, illegal) event.
func (h *svcHarness) consume(name string, apply func(m usecases.Meta) error) {
	h.seq++
	m := usecases.Meta{EventID: fmt.Sprintf("ev-%d", h.seq), Type: name, At: at(100 + h.seq)}
	h.last = func() error { return apply(m) }
	if err := apply(m); err != nil {
		h.t.Fatalf("%s returned %v, consumers skip deterministic problems", name, err)
	}
}

// group draws an order and one of its group numbers (or an unknown group 3).
func (h *svcHarness) group() (string, int, *svcOrder) {
	id := h.drawOrder()
	return id, rapid.IntRange(1, 3).Draw(h.t, "groupNo"), h.orders[id]
}

func (o *svcOrder) state(no int) customerorder.GroupStatus {
	if o == nil || no > len(o.groups) {
		return ""
	}
	return o.groups[no-1]
}

func (h *svcHarness) lock() {
	id, no, o := h.group()
	h.consume("FulfillmentLocked", func(m usecases.Meta) error {
		return h.consumer().ApplyFulfillmentLocked(h.ctx, m, usecases.FulfillmentLocked{
			AssignmentID: fmt.Sprintf("as-%s-%d", id, no), OrderID: id, GroupNo: no, NodeID: "fc-1", PromiseID: fmt.Sprintf("p-%s-%d", id, no),
		})
	})
	if o.state(no) == customerorder.GroupPromised {
		o.groups[no-1] = customerorder.GroupLocked
		h.cov.hit("lock:ok")
	}
}

func (h *svcHarness) ship() {
	id, no, o := h.group()
	h.consume("FulfillmentShipped", func(m usecases.Meta) error {
		return h.consumer().ApplyFulfillmentShipped(h.ctx, m, usecases.FulfillmentShipped{
			AssignmentID: fmt.Sprintf("as-%s-%d", id, no), OrderID: id, GroupNo: no, TrackingNumbers: []string{fmt.Sprintf("TRK-%s-%d", id, no)},
		})
	})
	switch o.state(no) {
	case customerorder.GroupPromised, customerorder.GroupLocked, customerorder.GroupCancellationRequested:
		o.groups[no-1] = customerorder.GroupShipped
		h.cov.hit("ship:ok")
		family := notice.FamilyGroupShipped
		h.expected = append(h.expected, svcEvent{"com.retailnetwork.commerce.customer-ordering.order.ShopperNoticeDecided", id,
			fmt.Sprintf("group=%d family=%s notifier=%s policy=%d", no, family, h.policy[family], h.version)})
	}
}

func (h *svcHarness) confirm() {
	id, no, o := h.group()
	h.consume("FulfillmentCancelled", func(m usecases.Meta) error {
		return h.consumer().ApplyFulfillmentCancelled(h.ctx, m, usecases.FulfillmentCancelled{OrderID: id, GroupNo: no})
	})
	switch o.state(no) {
	case customerorder.GroupPromised, customerorder.GroupLocked, customerorder.GroupCancellationRequested:
		o.groups[no-1] = customerorder.GroupCancelled
		h.cov.hit("confirm:ok")
	}
}

func (h *svcHarness) refuse() {
	id, no, o := h.group()
	h.consume("FulfillmentCancelRefused", func(m usecases.Meta) error {
		return h.consumer().ApplyFulfillmentCancelRefused(h.ctx, m, usecases.FulfillmentCancelRefused{OrderID: id, GroupNo: no, Reason: "in transit"})
	})
	switch o.state(no) {
	case customerorder.GroupCancellationRequested:
		o.groups[no-1], o.refused[no-1] = customerorder.GroupLocked, "in transit"
		h.cov.hit("refuse:ok")
	case customerorder.GroupLocked, customerorder.GroupShipped:
		o.refused[no-1] = "in transit"
	}
}

func (h *svcHarness) unkeepable() {
	id, no, o := h.group()
	h.consume("PromiseUnkeepable", func(m usecases.Meta) error {
		return h.consumer().ApplyPromiseUnkeepable(h.ctx, m, usecases.PromiseUnkeepable{PromiseID: fmt.Sprintf("p-%s-%d", id, no), OrderID: id, GroupNo: no, Reason: "late"})
	})
	if o.state(no) == customerorder.GroupPromised {
		o.groups[no-1], o.reasons[no-1] = customerorder.GroupCancelled, customerorder.UnkeepableReasonPrefix+"late"
		h.cov.hit("unkeepable:ok")
		h.expected = append(h.expected, svcEvent{"com.retailnetwork.commerce.customer-ordering.customerorder.CustomerOrderCancelled", id,
			fmt.Sprintf("groupNos=[%d] reason=%s", no, customerorder.UnkeepableReasonPrefix+"late")})
	}
}

// redeliver re-sends the last consumed event with the same CloudEvents id: the inbox claim
// absorbs it, nothing changes and nothing is published.
func (h *svcHarness) redeliver() {
	if h.last == nil {
		return
	}
	h.cov.hit("redeliver")
	if err := h.last(); err != nil {
		h.t.Fatalf("a redelivered event returned %v", err)
	}
}

// publishPolicy publishes the next notification policy: later notices carry its notifier and
// version.
func (h *svcHarness) publishPolicy() {
	rows := notice.DefaultRows()
	shipped := rapid.SampledFrom([]notice.Notifier{notice.NotifierMarketplace, notice.NotifierSeller, notice.NotifierNobody}).Draw(h.t, "notifier")
	for i := range rows {
		if rows[i].Family == notice.FamilyGroupShipped {
			rows[i].Notifier = shipped
		}
	}
	v, err := usecases.NotificationPolicies{Deps: h.deps}.Publish(h.ctx, rows)
	h.expectErr("Publish policy", err, nil)
	h.version++
	h.policy[notice.FamilyGroupShipped] = shipped
	if v.Version != h.version {
		h.t.Fatalf("published policy version %d, the model expects %d", v.Version, h.version)
	}
	h.cov.hit("policy:published")
}

func (h *svcHarness) consumer() usecases.Consumer { return usecases.Consumer{Deps: h.deps} }

func (h *svcHarness) view(id string) views.Order {
	v, err := usecases.GetOrder{Deps: h.deps}.Execute(h.ctx, customerorder.ID(id))
	if err != nil {
		h.t.Fatalf("GetOrder(%s): %v", id, err)
	}
	return v
}

// svcStatus is the order status table (ADR 0002 A1) over the states this model reaches.
func svcStatus(states []customerorder.GroupStatus) string {
	live := slices.DeleteFunc(slices.Clone(states), func(s customerorder.GroupStatus) bool { return s == customerorder.GroupCancelled })
	count := func(s customerorder.GroupStatus) int {
		return len(slices.DeleteFunc(slices.Clone(live), func(x customerorder.GroupStatus) bool { return x != s }))
	}
	switch {
	case len(live) == 0:
		return "CANCELLED"
	case count(customerorder.GroupShipped) == len(live):
		return "SHIPPED"
	case count(customerorder.GroupShipped) > 0:
		return "PARTIALLY_SHIPPED"
	case count(customerorder.GroupLocked) > 0:
		return "IN_FULFILLMENT"
	}
	return "PLACED"
}
