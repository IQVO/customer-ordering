package usecases_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/claudioed/customer-ordering/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/customer-ordering/internal/adapters/outbound/kafka"
	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

// The invariant, the event check and the step loop of the order service model test
// (order_service_model_prop_test.go).

// svcData is the union of the payload fields the model predicts.
type svcData struct {
	Groups        []struct{} `json:"groups"`
	GroupNos      []int      `json:"groupNos"`
	Reason        string     `json:"reason"`
	GroupNo       int        `json:"groupNo"`
	Family        string     `json:"family"`
	Notifier      string     `json:"notifier"`
	PolicyVersion int        `json:"policyVersion"`
}

// checkEvents encodes the events appended since the last step with the real Kafka encoder,
// decodes each as a CloudEvent and compares them, in order, with the model's prediction.
func (h *svcHarness) checkEvents() {
	all := h.store.Outbox().Events()
	msgs, err := kafka.NewEncoder().Encode(all[h.seen:]...)
	if err != nil {
		h.t.Fatalf("encode: %v", err)
	}
	got := make([]svcEvent, 0, len(msgs))
	for _, msg := range msgs {
		ev, err := cloudevents.Decode(msg.Value)
		if err != nil || ev.SpecVersion() != "1.0" {
			h.t.Fatalf("not a CloudEvents 1.0 message (%v): %s", err, msg.Value)
		}
		var d svcData
		if err := ev.DataAs(&d); err != nil {
			h.t.Fatalf("data of %s: %v", ev.Type(), err)
		}
		got = append(got, svcEvent{ev.Type(), ev.Subject(), svcDetail(ev.Type(), d)})
	}
	want := h.expected[min(h.seen, len(h.expected)):]
	if len(want) == 0 {
		want = []svcEvent{}
	}
	if !slices.Equal(got, want) {
		h.t.Fatalf("published\n got %+v\nwant %+v", got, want)
	}
	h.seen = len(all)
	h.expected = h.expected[:min(len(h.expected), h.seen)]
}

func svcDetail(typ string, d svcData) string {
	switch typ {
	case "com.retailnetwork.commerce.customer-ordering.customerorder.CustomerOrderPlaced":
		return fmt.Sprintf("groups=%d", len(d.Groups))
	case "com.retailnetwork.commerce.customer-ordering.customerorder.CustomerOrderCancelled":
		return fmt.Sprintf("groupNos=%v reason=%s", d.GroupNos, d.Reason)
	}
	return fmt.Sprintf("group=%d family=%s notifier=%s policy=%d", d.GroupNo, d.Family, d.Notifier, d.PolicyVersion)
}

// check compares every stored order with the model and the outbox with the predicted events.
func (h *svcHarness) check() {
	for _, id := range append([]string{"order-9"}, svcKeys...) {
		o := h.orders[id]
		if o == nil {
			if _, err := (usecases.GetOrder{Deps: h.deps}).Execute(h.ctx, customerorder.ID(id)); !errors.Is(err, ports.ErrNotFound) {
				h.t.Fatalf("GetOrder(%s) = %v, the model holds no such order", id, err)
			}
			continue
		}
		v := h.view(id)
		states := make([]customerorder.GroupStatus, len(v.Groups))
		reasons, refused := make([]string, len(v.Groups)), make([]string, len(v.Groups))
		for i, g := range v.Groups {
			states[i], reasons[i], refused[i] = customerorder.GroupStatus(g.Status), g.CancelReason, g.CancelRefusedReason
		}
		if !slices.Equal(states, o.groups) || !slices.Equal(reasons, o.reasons) || !slices.Equal(refused, o.refused) || v.Status != svcStatus(o.groups) || v.ShopperID != o.shopper {
			h.t.Fatalf("order %s is %s %v %q %q of %s, the model expects %s %v %q %q of %s", id, v.Status, states, reasons, refused, v.ShopperID,
				svcStatus(o.groups), o.groups, o.reasons, o.refused, o.shopper)
		}
		for _, s := range o.groups {
			h.cov.hit("state:" + string(s))
		}
	}
	h.checkEvents()
}

func runOrderServiceModel(t *rapid.T, cov svcCoverage) {
	h := newSvcHarness(t, cov)
	actions := map[string]func(){
		"place": h.place, "cancel": h.cancel, "lock": h.lock, "ship": h.ship, "confirm": h.confirm, "refuse": h.refuse,
		"unkeepable": h.unkeepable, "redeliver": h.redeliver, "publishPolicy": h.publishPolicy,
	}
	menu := []string{"place", "place", "place", "cancel", "cancel", "lock", "lock", "ship", "ship", "confirm", "refuse", "refuse", "unkeepable", "redeliver", "publishPolicy"}
	h.check()
	for range rapid.IntRange(5, 60).Draw(t, "steps") {
		name := rapid.SampledFrom(menu).Draw(t, "action")
		actions[name]()
		cov.hit("ran:" + name)
		h.check()
	}
}

// TestOrderServiceModelProp is the application-layer model test of the order service.
func TestOrderServiceModelProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) { runOrderServiceModel(rt, nil) })
}

// TestOrderServiceModelPropCoverage: the generators reach every idempotency and refusal
// outcome, every group state the service drives, and every action ran. It pools three rapid
// runs into one counter (the refused cancellation after a lock needs place, lock and cancel on
// the same order).
func TestOrderServiceModelPropCoverage(t *testing.T) {
	cov := svcCoverage{}
	for range 3 {
		rapid.Check(t, func(rt *rapid.T) { runOrderServiceModel(rt, cov) })
	}
	var missing []string
	for _, want := range []string{
		"place:ok", "place:replay", "place:otherShopper", "place:invalid",
		"cancel:ok", "cancel:repeat", "cancel:afterLock", "cancel:unknown", "cancel:invalid",
		"lock:ok", "ship:ok", "confirm:ok", "refuse:ok", "unkeepable:ok", "redeliver", "policy:published",
		"state:LOCKED", "state:SHIPPED", "state:CANCELLATION_REQUESTED", "state:CANCELLED",
	} {
		if cov[want] == 0 {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("the generators never reached %v (%v)", missing, cov)
	}
}
