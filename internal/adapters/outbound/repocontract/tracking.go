package repocontract

import (
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/readmodel"
)

// Fixture ids of the tracking cases: one const per reused literal.
const (
	assignFirst        = "as-1"
	assignLabelA       = "as-a"
	tnScans            = "TRK-D"
	scanOutForDelivery = "OUT_FOR_DELIVERY"
	scanAtStation      = "AT_STATION"
	tnDelivered        = "TRK-E"
	orderSignals       = "o-i"
	tnLost             = "TRK-L"
	tnMultiGroup       = "TRK-M"
	orderFirst         = "o-1"
	orderLost          = "o-l"
)

func packageByTN(t *testing.T, e Env, orderID, tn string) readmodel.Package {
	t.Helper()
	list, err := e.Tracking.Packages(bg(), orderID)
	must(t, err)
	for _, p := range list {
		if p.TrackingNumber == tn {
			return p
		}
	}
	t.Fatalf("package %s not listed for order %s: %+v", tn, orderID, list)
	return readmodel.Package{}
}

func testTracking(t *testing.T, e Env) {
	cases := []struct {
		name string
		run  func(*testing.T, Env)
	}{
		{"assignment links resolve and are replaced", trackingAssignmentLinksResolveAndAreReplaced},
		{"a label before the link is linked when the lock arrives", trackingALabelBeforeTheLinkIsLinkedWhenTheLockAr},
		{"a label after the link is linked at once", trackingALabelAfterTheLinkIsLinkedAtOnce},
		{"attached tracking numbers create linked rows", trackingAttachedTrackingNumbersCreateLinkedRows},
		{"scans: the newest wins, a scan may precede the label", trackingScansTheNewestWinsAScanMayPrecedeTheLabe},
		{"deliveries are remembered, listed per group and beat older scans", trackingDeliveriesAreRememberedListedPerGroupAnd},
		{"a delivery with only the assignment is linked by it", trackingADeliveryWithOnlyTheAssignmentIsLinkedBy},
		{"exceptions are recorded and linked", trackingExceptionsAreRecordedAndLinked},
		{"a void closes a labelled package only", trackingAVoidClosesALabelledPackageOnly},
		{"outcomes: the first one wins, are listed per group and survive later scans", trackingOutcomesAreRememberedListedPerGroupAndFinal},
		{"group signals accumulate per field and sort by group", trackingGroupSignalsAccumulatePerFieldAndSortByG},
		{"a cleared risk keeps its time and the other signal fields", trackingClearedRiskKeepsItsTime},
		{"a tracking number shared by several groups lists each of them", trackingSharedNumberHasASetOfGroups},
		{"a shared package is listed under each group of its order", trackingSharedPackageIsListedPerGroup},
		{"a delivery and an outcome reach every group of a shared number", trackingSharedDeliveryAndOutcomeReachEveryGroup},
		{"the assignment link joins the group set and a package may name only its order", trackingAssignmentLinkJoinsTheGroupSet},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, e) })
	}
}

func trackingAssignmentLinksResolveAndAreReplaced(t *testing.T, e Env) {
	_, err := e.Tracking.ResolveAssignment(bg(), assignFirst)
	wantErr(t, err, ports.ErrNotFound)
	must(t, e.Tracking.LinkAssignment(bg(), readmodel.AssignmentLink{AssignmentID: assignFirst, OrderID: orderFirst, GroupNo: 1, PromiseID: "p-1"}))
	l, err := e.Tracking.ResolveAssignment(bg(), assignFirst)
	must(t, err)
	if l != (readmodel.AssignmentLink{AssignmentID: assignFirst, OrderID: orderFirst, GroupNo: 1, PromiseID: "p-1"}) {
		t.Fatalf("link = %+v", l)
	}
	must(t, e.Tracking.LinkAssignment(bg(), readmodel.AssignmentLink{AssignmentID: assignFirst, OrderID: orderFirst, GroupNo: 2}))
	l, _ = e.Tracking.ResolveAssignment(bg(), assignFirst)
	if l.GroupNo != 2 || l.PromiseID != "" {
		t.Fatalf("link not replaced: %+v", l)
	}
}

func trackingALabelBeforeTheLinkIsLinkedWhenTheLockAr(t *testing.T, e Env) {
	must(t, e.Tracking.ApplyLabel(bg(), readmodel.Label{TrackingNumber: "TRK-A", AssignmentID: assignLabelA, Carrier: "NETWORK", At: at(1)}))
	list, err := e.Tracking.Packages(bg(), "o-a")
	must(t, err)
	if len(list) != 0 {
		t.Fatalf("an unlinked package must not be listed: %+v", list)
	}
	must(t, e.Tracking.LinkAssignment(bg(), readmodel.AssignmentLink{AssignmentID: assignLabelA, OrderID: "o-a", GroupNo: 3}))
	p := packageByTN(t, e, "o-a", "TRK-A")
	if p.GroupNo != 3 || p.Carrier != "NETWORK" || p.State != stateLabelled || p.AssignmentID != assignLabelA {
		t.Fatalf("package = %+v", p)
	}
}

func trackingALabelAfterTheLinkIsLinkedAtOnce(t *testing.T, e Env) {
	must(t, e.Tracking.LinkAssignment(bg(), readmodel.AssignmentLink{AssignmentID: "as-b", OrderID: "o-b", GroupNo: 1}))
	must(t, e.Tracking.ApplyLabel(bg(), readmodel.Label{TrackingNumber: "TRK-B", AssignmentID: "as-b", At: at(1)}))
	if p := packageByTN(t, e, "o-b", "TRK-B"); p.GroupNo != 1 || p.Carrier != "" || p.State != stateLabelled {
		t.Fatalf("package = %+v", p)
	}
}

func trackingAttachedTrackingNumbersCreateLinkedRows(t *testing.T, e Env) {
	must(t, e.Tracking.AttachTrackingNumbers(bg(), "o-c", 2, []string{"TRK-C1", "TRK-C2"}))
	list, err := e.Tracking.Packages(bg(), "o-c")
	must(t, err)
	if len(list) != 2 || list[0].TrackingNumber != "TRK-C1" || list[1].TrackingNumber != "TRK-C2" || list[0].GroupNo != 2 {
		t.Fatalf("packages = %+v", list)
	}
}

func trackingScansTheNewestWinsAScanMayPrecedeTheLabe(t *testing.T, e Env) {
	must(t, e.Tracking.AttachTrackingNumbers(bg(), "o-d", 1, []string{tnScans}))
	must(t, e.Tracking.ApplyScan(bg(), readmodel.Scan{TrackingNumber: tnScans, NodeID: "ds-2", State: scanOutForDelivery, At: at(50)}))
	must(t, e.Tracking.ApplyScan(bg(), readmodel.Scan{TrackingNumber: tnScans, NodeID: "ds-1", State: scanAtStation, At: at(40)}))
	p := packageByTN(t, e, "o-d", tnScans)
	if p.State != scanOutForDelivery || p.LastScanNodeID != "ds-2" || !p.LastScanAt.Equal(at(50)) {
		t.Fatalf("an older scan must not win: %+v", p)
	}
	must(t, e.Tracking.ApplyLabel(bg(), readmodel.Label{TrackingNumber: tnScans, AssignmentID: "as-d", At: at(60)}))
	if p := packageByTN(t, e, "o-d", tnScans); p.State != scanOutForDelivery {
		t.Fatalf("a late label must not reset the state: %+v", p)
	}
}

func trackingDeliveriesAreRememberedListedPerGroupAnd(t *testing.T, e Env) {
	must(t, e.Tracking.ApplyDelivery(bg(), readmodel.Delivery{TrackingNumber: tnDelivered, AssignmentID: "as-e", OrderID: "o-e", At: at(80)}))
	list, err := e.Tracking.DeliveredPackages(bg(), "o-e", 1)
	must(t, err)
	if len(list) != 0 {
		t.Fatalf("the group is not known yet: %+v", list)
	}
	must(t, e.Tracking.AttachTrackingNumbers(bg(), "o-e", 1, []string{tnDelivered}))
	list, err = e.Tracking.DeliveredPackages(bg(), "o-e", 1)
	must(t, err)
	if len(list) != 1 || list[0].TrackingNumber != tnDelivered || !list[0].At.Equal(at(80)) || list[0].OrderID != "o-e" {
		t.Fatalf("delivered = %+v", list)
	}
	must(t, e.Tracking.ApplyScan(bg(), readmodel.Scan{TrackingNumber: tnDelivered, NodeID: "ds-1", State: scanAtStation, At: at(70)}))
	p := packageByTN(t, e, "o-e", tnDelivered)
	if p.State != "DELIVERED" || !p.DeliveredAt.Equal(at(80)) {
		t.Fatalf("an older scan must not undo the delivery: %+v", p)
	}
}

func trackingADeliveryWithOnlyTheAssignmentIsLinkedBy(t *testing.T, e Env) {
	must(t, e.Tracking.LinkAssignment(bg(), readmodel.AssignmentLink{AssignmentID: "as-f", OrderID: "o-f", GroupNo: 4}))
	must(t, e.Tracking.ApplyDelivery(bg(), readmodel.Delivery{TrackingNumber: "TRK-F", AssignmentID: "as-f", At: at(5)}))
	if p := packageByTN(t, e, "o-f", "TRK-F"); p.GroupNo != 4 {
		t.Fatalf("package = %+v", p)
	}
}

func trackingExceptionsAreRecordedAndLinked(t *testing.T, e Env) {
	must(t, e.Tracking.ApplyException(bg(), readmodel.Exception{TrackingNumber: "TRK-G", OrderID: "o-g", Reason: reasonAddress, At: at(9)}))
	if p := packageByTN(t, e, "o-g", "TRK-G"); p.ExceptionReason != reasonAddress {
		t.Fatalf("package = %+v", p)
	}
}

func trackingAVoidClosesALabelledPackageOnly(t *testing.T, e Env) {
	must(t, e.Tracking.AttachTrackingNumbers(bg(), "o-h", 1, []string{"TRK-H1", "TRK-H2"}))
	must(t, e.Tracking.ApplyLabel(bg(), readmodel.Label{TrackingNumber: "TRK-H1", At: at(1)}))
	must(t, e.Tracking.ApplyScan(bg(), readmodel.Scan{TrackingNumber: "TRK-H2", State: scanAtStation, At: at(2)}))
	must(t, e.Tracking.ApplyVoid(bg(), "TRK-H1"))
	must(t, e.Tracking.ApplyVoid(bg(), "TRK-H2"))
	if p := packageByTN(t, e, "o-h", "TRK-H1"); p.State != "VOIDED" {
		t.Fatalf("H1 = %+v", p)
	}
	if p := packageByTN(t, e, "o-h", "TRK-H2"); p.State != scanAtStation {
		t.Fatalf("H2 = %+v", p)
	}
}

func trackingGroupSignalsAccumulatePerFieldAndSortByG(t *testing.T, e Env) {
	risk, verdict, late, unsrc := "NODE_DELAYED", "BROKEN", 660, "NO_STOCK"
	must(t, e.Tracking.PatchGroupSignal(bg(), readmodel.GroupSignalPatch{OrderID: orderSignals, GroupNo: 2, AtRiskReason: &risk}))
	must(t, e.Tracking.PatchGroupSignal(bg(), readmodel.GroupSignalPatch{OrderID: orderSignals, GroupNo: 1, UnsourceableReason: &unsrc}))
	must(t, e.Tracking.PatchGroupSignal(bg(), readmodel.GroupSignalPatch{OrderID: orderSignals, GroupNo: 2, PromiseVerdict: &verdict, LateByMinutes: &late}))
	got, err := e.Tracking.GroupSignals(bg(), orderSignals)
	must(t, err)
	if len(got) != 2 || got[0].GroupNo != 1 || got[0].UnsourceableReason != "NO_STOCK" || got[0].LateByMinutes != nil {
		t.Fatalf("signals = %+v", got)
	}
	g2 := got[1]
	if g2.AtRiskReason != "NODE_DELAYED" || g2.PromiseVerdict != "BROKEN" || g2.LateByMinutes == nil || *g2.LateByMinutes != 660 {
		t.Fatalf("group 2 = %+v", g2)
	}
	none, err := e.Tracking.GroupSignals(bg(), "o-none")
	must(t, err)
	if none == nil || len(none) != 0 {
		t.Fatalf("no signals must be an empty list, got %#v", none)
	}
}

func trackingOutcomesAreRememberedListedPerGroupAndFinal(t *testing.T, e Env) {
	must(t, e.Tracking.ApplyOutcome(bg(), readmodel.Outcome{TrackingNumber: tnLost, OrderID: orderLost, Kind: readmodel.OutcomeLost, At: at(90)}))
	list, err := e.Tracking.OutcomePackages(bg(), orderLost, 1)
	must(t, err)
	if len(list) != 0 {
		t.Fatalf("the group is not known yet: %+v", list)
	}
	must(t, e.Tracking.AttachTrackingNumbers(bg(), orderLost, 1, []string{tnLost, tnMultiGroup}))
	must(t, e.Tracking.ApplyOutcome(bg(), readmodel.Outcome{TrackingNumber: tnMultiGroup, OrderID: orderLost, Kind: readmodel.OutcomeReturned, At: at(85)}))
	list, err = e.Tracking.OutcomePackages(bg(), orderLost, 1)
	must(t, err)
	if len(list) != 2 || list[0].TrackingNumber != tnMultiGroup || list[0].Kind != readmodel.OutcomeReturned || !list[0].At.Equal(at(85)) ||
		list[1].TrackingNumber != tnLost || list[1].Kind != readmodel.OutcomeLost || !list[1].At.Equal(at(90)) || list[1].OrderID != orderLost {
		t.Fatalf("outcomes (oldest first) = %+v", list)
	}
	if other, err := e.Tracking.OutcomePackages(bg(), orderLost, 2); err != nil || len(other) != 0 {
		t.Fatalf("another group has no outcome: %+v %v", other, err)
	}
	trackingOutcomesAreFinal(t, e)
}

func trackingOutcomesAreFinal(t *testing.T, e Env) {
	t.Helper()
	// The first outcome wins, a later scan or outcome does not change the state.
	must(t, e.Tracking.ApplyOutcome(bg(), readmodel.Outcome{TrackingNumber: tnLost, OrderID: orderLost, Kind: readmodel.OutcomeReturned, At: at(95)}))
	must(t, e.Tracking.ApplyScan(bg(), readmodel.Scan{TrackingNumber: tnLost, NodeID: "hub-1", State: "IN_TRANSIT", At: at(100)}))
	p := packageByTN(t, e, orderLost, tnLost)
	if p.State != readmodel.OutcomeLost || p.Outcome != readmodel.OutcomeLost || !p.OutcomeAt.Equal(at(90)) {
		t.Fatalf("package = %+v", p)
	}
	// A package already reported delivered keeps the DELIVERED state, but the outcome is recorded.
	must(t, e.Tracking.ApplyDelivery(bg(), readmodel.Delivery{TrackingNumber: "TRK-N", OrderID: orderLost, At: at(50)}))
	must(t, e.Tracking.ApplyOutcome(bg(), readmodel.Outcome{TrackingNumber: "TRK-N", OrderID: orderLost, Kind: readmodel.OutcomeLost, At: at(60)}))
	if p := packageByTN(t, e, orderLost, "TRK-N"); p.State != "DELIVERED" || p.Outcome != readmodel.OutcomeLost {
		t.Fatalf("package = %+v", p)
	}
}

func trackingClearedRiskKeepsItsTime(t *testing.T, e Env) {
	const order = "o-risk-time"
	risk, verdict := "PREDICTED_LATE", "KEPT"
	riskAt := time.Date(2026, 10, 22, 21, 40, 0, 0, time.FixedZone("x", -3*3600))
	must(t, e.Tracking.PatchGroupSignal(bg(), readmodel.GroupSignalPatch{OrderID: order, GroupNo: 1, AtRiskReason: &risk, AtRiskAt: &riskAt}))
	must(t, e.Tracking.PatchGroupSignal(bg(), readmodel.GroupSignalPatch{OrderID: order, GroupNo: 2, PromiseVerdict: &verdict}))
	clearedAt, cleared := riskAt.Add(30*time.Minute), ""
	must(t, e.Tracking.PatchGroupSignal(bg(), readmodel.GroupSignalPatch{OrderID: order, GroupNo: 1, AtRiskReason: &cleared, AtRiskAt: &clearedAt}))
	must(t, e.Tracking.PatchGroupSignal(bg(), readmodel.GroupSignalPatch{OrderID: order, GroupNo: 1, PromiseVerdict: &verdict}))
	got, err := e.Tracking.GroupSignals(bg(), order)
	must(t, err)
	if len(got) != 2 {
		t.Fatalf("signals = %+v", got)
	}
	if g := got[0]; g.AtRiskReason != "" || !g.AtRiskAt.Equal(clearedAt) || g.AtRiskAt.Location() != time.UTC || g.PromiseVerdict != verdict {
		t.Fatalf("group 1 = %+v", g)
	}
	if !got[1].AtRiskAt.IsZero() {
		t.Fatalf("a group without a risk fact has no risk time, got %v", got[1].AtRiskAt)
	}
}
