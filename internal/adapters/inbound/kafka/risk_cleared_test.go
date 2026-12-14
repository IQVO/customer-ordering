package kafka_test

import (
	"context"
	"strings"
	"testing"

	kafkaconsumer "github.com/claudioed/customer-ordering/internal/adapters/inbound/kafka"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
)

func (w *world) atRiskReason(t *testing.T, groupNo int) string {
	t.Helper()
	v, err := usecases.GetOrderTracking{Deps: w.deps}.Execute(context.Background(), orderID)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range v.Groups {
		if g.GroupNo == groupNo {
			return g.AtRiskReason
		}
	}
	t.Fatalf("no group %d", groupNo)
	return ""
}

// PromiseRiskCleared (delivery-promise ADR 0034) removes the at-risk reason;
// HOLD_LAPSED is a free-text reason like any other; unknown fields are ignored;
// a clear older than the latest risk (detectedAt vs clearedAt) changes nothing.
func TestPromiseRiskClearedClearsTheAtRiskSignal(t *testing.T) {
	w := newWorld(t)
	c := &kafkaconsumer.Consumer{Name: "p", Topic: kafkaconsumer.DeliveryPromiseTopic, Handlers: kafkaconsumer.DeliveryPromiseHandlers(w.consumer()), Logger: testLogger(), DLQ: &fakeDLQWriter{}, DeadLetterInvalid: true}
	risk := func(id, reason, at string) []byte {
		return event(id, kafkaconsumer.TypePromiseAtRisk, map[string]any{"promiseId": "p-1", "orderId": orderID, "reason": reason, "detectedAt": at})
	}
	clear := func(id, at string) []byte {
		return event(id, kafkaconsumer.TypePromiseRiskCleared, map[string]any{
			"promiseId": "p-1", "orderId": orderID, "groupNo": 1, "clearedReason": "PREDICTED_LATE", "clearedAt": at, "futureField": map[string]any{"x": 1},
		})
	}
	for _, s := range []struct {
		id    string
		value []byte
		want  string
	}{
		{"r1", risk("r1", "HOLD_LAPSED", "2026-10-22T21:00:00Z"), "HOLD_LAPSED"},
		{"c1", clear("c1", "2026-10-22T21:30:00Z"), ""},
		{"r2", risk("r2", "PREDICTED_LATE", "2026-10-22T22:00:00Z"), "PREDICTED_LATE"},
		{"c2", clear("c2", "2026-10-22T21:45:00Z"), "PREDICTED_LATE"}, // older than r2: kept
		{"r3", risk("r3", "BOOKING_MOVED", "2026-10-22T21:50:00Z"), "PREDICTED_LATE"},
		{"c3", clear("c3", "2026-10-22T22:10:00Z"), ""},
	} {
		if err := handle(t, c, s.value); err != nil {
			t.Fatalf("%s: %v", s.id, err)
		}
		if !w.claimed(t, s.id) {
			t.Fatalf("%s not claimed", s.id)
		}
		if got := w.atRiskReason(t, 1); got != s.want {
			t.Fatalf("%s: at-risk reason %q, want %q", s.id, got, s.want)
		}
	}
}

func TestAMalformedPromiseRiskClearedIsRefused(t *testing.T) {
	w := newWorld(t)
	c := &kafkaconsumer.Consumer{Name: "p", Topic: kafkaconsumer.DeliveryPromiseTopic, Handlers: kafkaconsumer.DeliveryPromiseHandlers(w.consumer()), Logger: testLogger(), DLQ: &fakeDLQWriter{}, DeadLetterInvalid: true}
	for name, data := range map[string]map[string]any{
		"no promiseId":     {"orderId": orderID, "groupNo": 1, "clearedAt": "2026-10-22T22:10:00Z"},
		"no orderId":       {"promiseId": "p-1", "groupNo": 1, "clearedAt": "2026-10-22T22:10:00Z"},
		"clearedAt a word": {"promiseId": "p-1", "orderId": orderID, "groupNo": 1, "clearedAt": "soon"},
	} {
		err := handle(t, c, event("bad-"+name, kafkaconsumer.TypePromiseRiskCleared, data))
		// A poison error ("poison message: malformed event payload: ...") is
		// dead-lettered at once; any other error is retried as transient.
		if err == nil || !strings.HasPrefix(err.Error(), "poison message: malformed event payload") {
			t.Fatalf("%s must be dead-lettered as a malformed payload, got %v", name, err)
		}
		if w.claimed(t, "bad-"+name) {
			t.Fatalf("%s: a poison event must not be claimed", name)
		}
	}
}
