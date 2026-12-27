package repocontract

import (
	"reflect"
	"testing"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

func change(id string, groupNo, minute int) customerorder.ChangeRecord {
	return customerorder.ChangeRecord{
		DeliveryChange: customerorder.DeliveryChange{
			OrderID: "order-c", ChangeID: id, GroupNo: groupNo, PromiseID: "p-change", AssignmentID: "a-change",
			Kind: customerorder.DeliveryChangeHold, NotBeforeDate: "2026-10-26", TrackingNumbers: []string{"T1"},
		},
		State: customerorder.DeliveryChangeStateRequested, RequestedAt: at(minute),
	}
}

func testDeliveryChanges(t *testing.T, e Env) {
	must(t, e.Orders.Save(bg(), newOrder(t, "order-c")))
	_, err := e.Changes.Get(bg(), "none")
	wantErr(t, err, ports.ErrNotFound)

	first := change("c-2", 1, 1)
	must(t, e.Changes.Save(bg(), first))
	got, err := e.Changes.Get(bg(), "c-2")
	must(t, err)
	if !reflect.DeepEqual(got, first) {
		t.Fatalf("got %+v want %+v", got, first)
	}
	wantErr(t, e.Changes.Save(bg(), change("c-3", 1, 2)), customerorder.ErrDeliveryChangePending)
	must(t, e.Changes.Save(bg(), change("c-1", 2, 3)))

	first.State, first.Reason, first.AnsweredAt = customerorder.DeliveryChangeStateRefused, "DATE_PASSED", at(4)
	must(t, e.Changes.Save(bg(), first))
	// An answered change no longer blocks the group.
	must(t, e.Changes.Save(bg(), change("c-3", 1, 5)))

	all, err := e.Changes.ListByOrder(bg(), "order-c")
	must(t, err)
	if len(all) != 3 || all[0].ChangeID != "c-2" || all[1].ChangeID != "c-1" || all[2].ChangeID != "c-3" || !reflect.DeepEqual(all[0], first) {
		t.Fatalf("list = %+v", all)
	}
	none, err := e.Changes.ListByOrder(bg(), "other")
	must(t, err)
	if len(none) != 0 {
		t.Fatalf("list of another order = %+v", none)
	}
}
