package http_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/claudioed/customer-ordering/internal/application/promising"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
)

func TestDeliveryChangeRoutesWithThePolicyOff(t *testing.T) {
	e := newEnv(t)
	id := e.placed()
	r := e.do("GET", "/orders/"+id+"/delivery-change-options", "", "")
	if groups, ok := r.json(t)["groups"].([]any); r.Status != 200 || !ok || len(groups) != 0 {
		t.Fatalf("options = %d %s", r.Status, r.Body)
	}
	r = e.do("POST", "/orders/"+id+"/delivery-changes", "change-1", `{"groupNo":1,"kind":"HOLD","holdDays":1}`)
	if r.Status != 409 || r.json(t)["type"] != "/problems/delivery-changes-disabled" {
		t.Fatalf("request = %d %s", r.Status, r.Body)
	}
	if r = e.do("GET", "/orders/none/delivery-change-options", "", ""); r.Status != 404 {
		t.Fatalf("unknown order = %d %s", r.Status, r.Body)
	}
}

func TestDeliveryChangeRequestIsAcceptedAndReplayed(t *testing.T) {
	e := newEnvWith(t, slog.New(slog.DiscardHandler), true)
	id := e.placed()
	consumer := usecases.Consumer{Deps: usecases.Deps{
		Orders: e.store.Orders(), Tracking: e.store.Tracking(), Inbox: e.store.Inbox(), Outbox: e.store.Outbox(), UoW: e.store.UnitOfWork(), Clock: e.clock,
	}}
	err := consumer.ApplyFulfillmentLocked(context.Background(), usecases.Meta{EventID: "l-1"}, usecases.FulfillmentLocked{AssignmentID: "as-1", OrderID: id, GroupNo: 1, NodeID: "fc-1"})
	if err != nil {
		t.Fatal(err)
	}
	e.gw.Days = map[string][]promising.LaterDay{"p-1": {{DeliveryDay: "2026-10-26", WindowStart: "2026-10-26T10:00:00Z", WindowEnd: "2026-10-26T12:00:00Z", TimeZone: "UTC"}}}
	path := "/orders/" + id + "/delivery-changes"
	body := `{"groupNo":1,"kind":"LATER_DAY","deliveryDay":"2026-10-26"}`

	r := e.do("GET", "/orders/"+id+"/delivery-change-options", "", "")
	if r.Status != 200 || !strings.Contains(r.Body, `"eligible":true`) || !strings.Contains(r.Body, `"deliveryDay":"2026-10-26"`) || !strings.Contains(r.Body, `"reason":"GROUP_STATE"`) {
		t.Fatalf("options = %d %s", r.Status, r.Body)
	}
	assertChangeRefusals(t, e, path)
	assertChangeRecorded(t, e, id, path, body)
}

func assertChangeRefusals(t *testing.T, e *env, path string) {
	t.Helper()
	refusals := map[string]struct {
		body, slug string
		status     int
	}{
		"other day":     {`{"groupNo":1,"kind":"LATER_DAY","deliveryDay":"2026-10-27"}`, "delivery-change-day-unavailable", 422},
		"not locked":    {`{"groupNo":2,"kind":"HOLD","holdDays":1}`, "delivery-change-not-eligible", 409},
		"unknown group": {`{"groupNo":9,"kind":"HOLD","holdDays":1}`, "not-found", 404},
		"invalid":       {`{"groupNo":1,"kind":"HOLD"}`, "validation-failed", 422},
		"unknown field": {`{"groupNo":1,"why":1}`, "malformed-request", 400},
	}
	for name, c := range refusals {
		r := e.do("POST", path, "refused-"+strings.ReplaceAll(name, " ", "-"), c.body)
		if r.Status != c.status || r.json(t)["type"] != "/problems/"+c.slug {
			t.Fatalf("%s = %d %s", name, r.Status, r.Body)
		}
	}
}

func assertChangeRecorded(t *testing.T, e *env, id, path, body string) {
	t.Helper()
	first := e.do("POST", path, "change-1", body)
	if first.Status != 202 || first.json(t)["state"] != "REQUESTED" || first.json(t)["notBeforeDate"] != "2026-10-26" {
		t.Fatalf("request = %d %s", first.Status, first.Body)
	}
	again := e.do("POST", path, "change-1", body)
	if again.Status != 202 || again.Body != first.Body || again.Header.Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay = %d %s", again.Status, again.Body)
	}
	r := e.do("POST", path, "change-2", body)
	if r.Status != 409 || r.json(t)["type"] != "/problems/delivery-change-pending" {
		t.Fatalf("second = %d %s", r.Status, r.Body)
	}
	r = e.do("GET", "/orders/"+id+"/delivery-change-options", "", "")
	if !strings.Contains(r.Body, `"reason":"CHANGE_PENDING"`) || !strings.Contains(r.Body, `"state":"REQUESTED"`) {
		t.Fatalf("options = %d %s", r.Status, r.Body)
	}
}
