package usecases_test

import (
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/application/usecases"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

// riskOf returns the at-risk reason the tracking view shows for the group.
func riskOf(t *testing.T, f *fx, id string, groupNo int) string {
	t.Helper()
	v, err := usecases.GetOrderTracking{Deps: f.deps}.Execute(bg(), customerorder.ID(id))
	must(t, err)
	for _, g := range v.Groups {
		if g.GroupNo == groupNo {
			return g.AtRiskReason
		}
	}
	t.Fatalf("order %s has no group %d", id, groupNo)
	return ""
}

func atRisk(t *testing.T, f *fx, id, reason string, detectedAt time.Time) {
	t.Helper()
	promiseID := f.order(id).Groups()[0].PromiseID
	must(t, f.consumer().ApplyPromiseAtRisk(bg(), f.meta("t"), usecases.PromiseAtRisk{PromiseID: promiseID, OrderID: id, Reason: reason, DetectedAt: detectedAt}))
}

func cleared(t *testing.T, f *fx, id string, clearedAt time.Time) {
	t.Helper()
	promiseID := f.order(id).Groups()[0].PromiseID
	must(t, f.consumer().ApplyPromiseRiskCleared(bg(), f.meta("t"), usecases.PromiseRiskCleared{
		PromiseID: promiseID, OrderID: id, GroupNo: 1, ClearedReason: "PREDICTED_LATE", ClearedAt: clearedAt,
	}))
}

func TestRiskClearedRemovesTheAtRiskReason(t *testing.T) {
	f := newFx(t)
	id := f.place()
	atRisk(t, f, id, "PREDICTED_LATE", at(20))
	if got := riskOf(t, f, id, 1); got != "PREDICTED_LATE" {
		t.Fatalf("at risk = %q", got)
	}
	cleared(t, f, id, at(30))
	if got := riskOf(t, f, id, 1); got != "" {
		t.Fatalf("a cleared promise must show no risk, got %q", got)
	}
}

func TestRiskClearedAtTheSameInstantAsTheRiskClearsIt(t *testing.T) {
	f := newFx(t)
	id := f.place()
	atRisk(t, f, id, "PREDICTED_LATE", at(20))
	cleared(t, f, id, at(20))
	if got := riskOf(t, f, id, 1); got != "" {
		t.Fatalf("risk = %q", got)
	}
}

func TestRiskClearedOlderThanTheLatestRiskKeepsIt(t *testing.T) {
	f := newFx(t)
	id := f.place()
	atRisk(t, f, id, "PREDICTED_LATE", at(20))
	atRisk(t, f, id, "DEPARTURE_CANCELLED", at(40))
	cleared(t, f, id, at(30)) // delivered late: it cleared the first risk, not the second
	if got := riskOf(t, f, id, 1); got != "DEPARTURE_CANCELLED" {
		t.Fatalf("an older clear must not remove a newer risk, got %q", got)
	}
}

func TestAtRiskOlderThanTheClearIsNotRaisedAgain(t *testing.T) {
	f := newFx(t)
	id := f.place()
	atRisk(t, f, id, "PREDICTED_LATE", at(20))
	cleared(t, f, id, at(30))
	atRisk(t, f, id, "PREDICTED_LATE", at(10)) // a stale risk delivered after the clear
	if got := riskOf(t, f, id, 1); got != "" {
		t.Fatalf("a risk older than the clear must not come back, got %q", got)
	}
	atRisk(t, f, id, "BOOKING_MOVED", at(50))
	if got := riskOf(t, f, id, 1); got != "BOOKING_MOVED" {
		t.Fatalf("a newer risk must show, got %q", got)
	}
}

func TestAtRiskReplayedAfterANewerClearStaysCleared(t *testing.T) {
	f := newFx(t)
	id := f.place()
	atRisk(t, f, id, "PREDICTED_LATE", at(20))
	cleared(t, f, id, at(30))                  // the clear moves the group's risk time to minute 30
	atRisk(t, f, id, "PREDICTED_LATE", at(20)) // the same risk redelivered under a new event id
	if got := riskOf(t, f, id, 1); got != "" {
		t.Fatalf("a risk replayed after a newer clear must not come back, got %q", got)
	}
}

func TestRiskClearedWithoutARiskIsANoOp(t *testing.T) {
	f := newFx(t)
	id := f.place()
	cleared(t, f, id, at(30))
	if got := riskOf(t, f, id, 1); got != "" {
		t.Fatalf("risk = %q", got)
	}
	atRisk(t, f, id, "HOLD_LAPSED", at(40))
	if got := riskOf(t, f, id, 1); got != "HOLD_LAPSED" {
		t.Fatalf("HOLD_LAPSED is a reason like any other, got %q", got)
	}
}

func TestRiskWithoutDetectedAtFallsBackToTheEventTime(t *testing.T) {
	f := newFx(t)
	id := f.place()
	atRisk(t, f, id, "PREDICTED_LATE", time.Time{}) // event time at(100+n)
	cleared(t, f, id, at(50))                       // older than the event time
	if got := riskOf(t, f, id, 1); got != "PREDICTED_LATE" {
		t.Fatalf("risk = %q", got)
	}
	cleared(t, f, id, at(500))
	if got := riskOf(t, f, id, 1); got != "" {
		t.Fatalf("risk = %q", got)
	}
}

func TestRiskClearedForAnUnknownOrderOrPromiseIsSkipped(t *testing.T) {
	f := newFx(t)
	id := f.place()
	c := f.consumer()
	for name, in := range map[string]usecases.PromiseRiskCleared{
		"unknown order":   {PromiseID: "p", OrderID: "order-nope", GroupNo: 1, ClearedAt: at(1)},
		"unknown promise": {PromiseID: "nope", OrderID: id, GroupNo: 1, ClearedAt: at(1)},
	} {
		if err := c.ApplyPromiseRiskCleared(bg(), f.meta("t"), in); err != nil {
			t.Errorf("%s: a skippable event must not fail: %v", name, err)
		}
	}
}
