package kafka_test

import (
	"context"
	"testing"

	kafkaconsumer "github.com/claudioed/customer-ordering/internal/adapters/inbound/kafka"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

func holdEvent(id, typ, changeID, assignment string, group int) []byte {
	return event(id, typ, map[string]any{"changeId": changeID, "orderId": orderID, "groupNo": group, "assignmentId": assignment, "notBeforeDate": "2026-10-26", "reason": "DATE_PASSED"})
}

func TestDeliveryHoldAnswersAreApplied(t *testing.T) {
	w := newWorld(t)
	w.deps.Changes = w.store.Changes()
	c := &kafkaconsumer.Consumer{Name: "last-mile", Handlers: kafkaconsumer.LastMileHandlers(w.consumer()), Logger: testLogger()}
	ctx := context.Background()
	pending := func(id string, group int) {
		t.Helper()
		err := w.deps.Changes.Save(ctx, customerorder.ChangeRecord{
			DeliveryChange: customerorder.DeliveryChange{OrderID: orderID, ChangeID: id, GroupNo: group, PromiseID: "p-1", AssignmentID: "as-1", Kind: customerorder.DeliveryChangeHold, NotBeforeDate: "2026-10-26"},
			State:          customerorder.DeliveryChangeStateRequested,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	pending("c-1", 1)
	handle := func(value []byte) {
		t.Helper()
		if err := c.HandleMessage(ctx, value); err != nil {
			t.Fatal(err)
		}
	}
	state := func(id string) customerorder.ChangeRecord {
		t.Helper()
		rec, err := w.deps.Changes.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	// Unknown changes and answers naming another group or assignment are skipped.
	handle(holdEvent("a1", kafkaconsumer.TypeDeliveryHoldAccept, "none", "as-1", 1))
	handle(holdEvent("a2", kafkaconsumer.TypeDeliveryHoldAccept, "c-1", "other", 1))
	handle(holdEvent("a3", kafkaconsumer.TypeDeliveryHoldAccept, "c-1", "as-1", 2))
	if got := state("c-1"); got.State != customerorder.DeliveryChangeStateRequested {
		t.Fatalf("state = %+v", got)
	}
	handle(holdEvent("r1", kafkaconsumer.TypeDeliveryHoldRefused, "c-1", "as-1", 1))
	handle(holdEvent("a4", kafkaconsumer.TypeDeliveryHoldAccept, "c-1", "as-1", 1)) // answered already
	if got := state("c-1"); got.State != customerorder.DeliveryChangeStateRefused || got.Reason != "DATE_PASSED" {
		t.Fatalf("state = %+v", got)
	}
	pending("c-2", 1)
	handle(holdEvent("a5", kafkaconsumer.TypeDeliveryHoldAccept, "c-2", "as-1", 1))
	if got := state("c-2"); got.State != customerorder.DeliveryChangeStateApplied {
		t.Fatalf("state = %+v", got)
	}
}
