package customerorder_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
	"github.com/claudioed/customer-ordering/internal/domain/shipto"
)

var changeNow = time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)

type changeOpt struct {
	tier        customerorder.Tier
	status      customerorder.GroupStatus
	assignment  string
	tracking    []string
	delivered   []string
	pickupPoint string
}

func changeOrder(t *testing.T, o changeOpt) *customerorder.CustomerOrder {
	t.Helper()
	g := customerorder.GroupPromise{
		GroupNo: 1, PromiseID: "p-1", Tier: customerorder.TierNextDay, WitnessNodeID: "fc-1", ShipBy: changeNow,
		DeliverByEarliest: changeNow, DeliverByLatest: changeNow.Add(time.Hour), LineNos: []int{1},
		Status: o.status, AssignmentID: o.assignment, TrackingNumbers: o.tracking, DeliveredTrackingNumbers: o.delivered,
	}
	if o.tier != "" {
		g.Tier = o.tier
	}
	switch o.status {
	case customerorder.GroupShipped:
		g.LockedAt, g.ShippedAt = changeNow, changeNow
	case customerorder.GroupLocked:
		g.LockedAt = changeNow
	case customerorder.GroupCancellationRequested:
		g.CancelRequestedAt, g.CancelReason = changeNow, "changed my mind"
	}
	if len(o.delivered) > 0 {
		g.DeliveredAt = changeNow
	}
	status := map[customerorder.GroupStatus]customerorder.Status{
		customerorder.GroupPromised: customerorder.StatusPlaced, customerorder.GroupLocked: customerorder.StatusInFulfillment,
		customerorder.GroupShipped: customerorder.StatusShipped, customerorder.GroupCancellationRequested: customerorder.StatusPlaced,
	}[o.status]
	s := customerorder.Snapshot{
		ID: "o-1", ShopperID: "s-1", DestinationPostalPrefix: "787", Status: status, PlacedAt: changeNow, Version: 3,
		Lines:  []customerorder.OrderLine{{LineNo: 1, CatalogItemID: "sku-1", Quantity: 1}},
		Groups: []customerorder.GroupPromise{g}, PickupPointID: o.pickupPoint,
	}
	if o.pickupPoint == "" {
		s.ShipTo = shipto.ShipTo{Name: "Ana Example", Line1: "1 Sample Street", City: "Austin", Region: "TX", PostalCode: "78701", CountryCode: "US"}
	}
	order, err := customerorder.Restore(s)
	if err != nil {
		t.Fatal(err)
	}
	return order
}

func pkg(tn, state string) customerorder.PackageFact {
	return customerorder.PackageFact{TrackingNumber: tn, State: state}
}

func TestDeliveryChangeEligibility(t *testing.T) {
	locked := changeOpt{status: customerorder.GroupLocked, assignment: "a-1"}
	shipped := changeOpt{status: customerorder.GroupShipped, assignment: "a-1", tracking: []string{"T1", "T2"}}
	with := func(o changeOpt, f func(*changeOpt)) changeOpt { f(&o); return o }
	cases := []struct {
		name    string
		order   changeOpt
		facts   customerorder.ChangeFacts
		reason  string
		numbers []string
	}{
		{"locked without packages", locked, customerorder.ChangeFacts{}, "", []string{}},
		{"locked with packages", locked, customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T2", "LABELLED"), pkg("T1", ""), pkg("T0", "VOIDED")}}, "", []string{"T1", "T2"}},
		{"shipped on the way", shipped, customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T1", "HANDED_OVER"), pkg("T2", "IN_TRANSIT")}}, "", []string{"T1", "T2"}},
		{"shipped with a package unknown", shipped, customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T1", "LABELLED")}}, "PACKAGE_STATE", nil},
		{"shipped with a package without a state", shipped, customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T1", "LABELLED"), pkg("T2", "")}}, "PACKAGE_STATE", nil},
		{"shipped with only voided labels", with(shipped, func(o *changeOpt) { o.tracking = []string{"T1"} }), customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T1", "VOIDED")}}, "PACKAGE_STATE", nil},
		{"at the station", locked, customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T1", "AT_STATION")}}, "PACKAGE_STATE", nil},
		{"lost", locked, customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T1", "LOST")}}, "PACKAGE_STATE", nil},
		{"one package delivered", with(shipped, func(o *changeOpt) { o.delivered = []string{"T1"} }), customerorder.ChangeFacts{Packages: []customerorder.PackageFact{pkg("T1", "IN_TRANSIT"), pkg("T2", "IN_TRANSIT")}}, "PACKAGE_STATE", nil},
		{"pickup order", with(locked, func(o *changeOpt) { o.pickupPoint = "pnt-1" }), customerorder.ChangeFacts{}, "PICKUP_ORDER", nil},
		{"consolidated", with(locked, func(o *changeOpt) { o.tier = customerorder.TierConsolidated }), customerorder.ChangeFacts{}, "CONSOLIDATED", nil},
		{"not locked", with(locked, func(o *changeOpt) { o.status, o.assignment = customerorder.GroupPromised, "" }), customerorder.ChangeFacts{}, "GROUP_STATE", nil},
		{"cancel requested", with(locked, func(o *changeOpt) { o.status = customerorder.GroupCancellationRequested }), customerorder.ChangeFacts{}, "GROUP_STATE", nil},
		{"no assignment", with(shipped, func(o *changeOpt) { o.assignment = "" }), customerorder.ChangeFacts{}, "NO_ASSIGNMENT", nil},
		{"shared package", locked, customerorder.ChangeFacts{Shared: true}, "SHARED_PACKAGE", nil},
		{"at risk", locked, customerorder.ChangeFacts{AtRisk: true}, "PROMISE_AT_RISK", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			numbers, reason, err := changeOrder(t, c.order).DeliveryChangeEligibility(1, c.facts)
			if err != nil || reason != c.reason || !reflect.DeepEqual(numbers, c.numbers) {
				t.Fatalf("got %v %q %v, want %v %q", numbers, reason, err, c.numbers, c.reason)
			}
		})
	}
	if _, _, err := changeOrder(t, locked).DeliveryChangeEligibility(9, customerorder.ChangeFacts{}); !errors.Is(err, customerorder.ErrUnknownGroup) {
		t.Fatalf("unknown group: %v", err)
	}
}

func TestRequestAndAnswerADeliveryChange(t *testing.T) {
	o := changeOrder(t, changeOpt{status: customerorder.GroupLocked, assignment: "a-1"})
	in := customerorder.ChangeRequest{ChangeID: "c-1", GroupNo: 1, Kind: customerorder.DeliveryChangeHold, NotBeforeDate: "2026-10-26", TrackingNumbers: []string{"T1"}}
	rec, events, err := o.RequestDeliveryChange(in, changeNow)
	if err != nil {
		t.Fatal(err)
	}
	want := customerorder.DeliveryChange{
		OrderID: "o-1", ChangeID: "c-1", GroupNo: 1, PromiseID: "p-1", AssignmentID: "a-1",
		Kind: customerorder.DeliveryChangeHold, NotBeforeDate: "2026-10-26", TrackingNumbers: []string{"T1"},
	}
	if !reflect.DeepEqual(rec.DeliveryChange, want) || rec.State != customerorder.DeliveryChangeStateRequested || !rec.RequestedAt.Equal(changeNow) || o.Version() != 3 {
		t.Fatalf("record = %+v", rec)
	}
	requested, ok := events[0].(customerorder.DeliveryChangeRequested)
	if !ok || len(events) != 1 || requested.Version != 3 || !reflect.DeepEqual(requested.DeliveryChange, want) {
		t.Fatalf("events = %+v", events)
	}

	assertAnswers(t, rec)
}

func assertAnswers(t *testing.T, rec customerorder.ChangeRecord) {
	t.Helper()
	applied := rec
	got := applied.Apply(4, changeNow.Add(time.Minute))
	if e, ok := got[0].(customerorder.DeliveryChangeApplied); !ok || e.Version != 4 || applied.State != customerorder.DeliveryChangeStateApplied || !applied.AnsweredAt.Equal(changeNow.Add(time.Minute)) {
		t.Fatalf("applied = %+v %+v", applied, got)
	}
	if applied.Apply(4, changeNow) != nil || applied.Refuse("X", 4, changeNow) != nil || applied.State != customerorder.DeliveryChangeStateApplied {
		t.Fatalf("an answered change must not move: %+v", applied)
	}

	for reason, stored := range map[string]string{"DATE_PASSED": "DATE_PASSED", "a free text": "REFUSED", "": "REFUSED", strings.Repeat("A", 65): "REFUSED"} {
		refused := rec
		got := refused.Refuse(reason, 5, changeNow)
		e, ok := got[0].(customerorder.DeliveryChangeRefused)
		if !ok || e.Reason != stored || e.Version != 5 || refused.Reason != stored || refused.State != customerorder.DeliveryChangeStateRefused {
			t.Fatalf("refuse %q = %+v %+v", reason, refused, got)
		}
	}
}

func TestRequestDeliveryChangeRefusesBadInput(t *testing.T) {
	o := changeOrder(t, changeOpt{status: customerorder.GroupLocked, assignment: "a-1"})
	good := customerorder.ChangeRequest{ChangeID: "c-1", GroupNo: 1, Kind: customerorder.DeliveryChangeLaterDay, NotBeforeDate: "2026-10-26"}
	for name, edit := range map[string]func(*customerorder.ChangeRequest){
		"no id":    func(r *customerorder.ChangeRequest) { r.ChangeID = "" },
		"bad kind": func(r *customerorder.ChangeRequest) { r.Kind = "SOONER" },
		"bad date": func(r *customerorder.ChangeRequest) { r.NotBeforeDate = "tomorrow" },
	} {
		in := good
		edit(&in)
		if _, _, err := o.RequestDeliveryChange(in, changeNow); !errors.Is(err, shared.ErrValidation) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	in := good
	in.GroupNo = 9
	if _, _, err := o.RequestDeliveryChange(in, changeNow); !errors.Is(err, customerorder.ErrUnknownGroup) {
		t.Fatalf("unknown group: %v", err)
	}
	unassigned := changeOrder(t, changeOpt{status: customerorder.GroupPromised})
	if _, _, err := unassigned.RequestDeliveryChange(good, changeNow); !errors.Is(err, shared.ErrValidation) {
		t.Fatalf("no assignment: %v", err)
	}
	err := customerorder.NotEligible(2, "CONSOLIDATED")
	if !errors.Is(err, customerorder.ErrDeliveryChangeNotEligible) || !strings.Contains(err.Error(), "group 2: CONSOLIDATED") {
		t.Fatalf("err = %v", err)
	}
}
