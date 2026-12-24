package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	httpadapter "github.com/claudioed/customer-ordering/internal/adapters/inbound/http"
	"github.com/claudioed/customer-ordering/internal/adapters/outbound/ids"
	"github.com/claudioed/customer-ordering/internal/adapters/outbound/memory"
	"github.com/claudioed/customer-ordering/internal/application/promising"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
	"github.com/claudioed/customer-ordering/internal/domain/shopper"
)

var fuzzKeys atomic.Int64

// fuzzRig is the router over an in-memory store with one shopper and two quotable offers, driven
// through a recorder (no listener: a fuzz run makes millions of requests and would exhaust the
// ephemeral ports of a real one).
type fuzzRig struct{ h http.Handler }

func newFuzzRig(t *testing.T) *fuzzRig {
	t.Helper()
	s := memory.NewStore(memory.NewClock(t0))
	gw := memory.NewPromiseGateway()
	deps := usecases.Deps{
		Orders: s.Orders(), Shoppers: s.Shoppers(), Tracking: s.Tracking(), Policies: s.Policies(), Inbox: s.Inbox(), Outbox: s.Outbox(), UoW: s.UnitOfWork(),
		Promises: gw, Clock: memory.NewClock(t0), IDs: &memory.SequentialIDs{},
	}
	sh, err := shopper.Register(shopper.NewShopper{ID: "shopper-1", Email: "ana@example.com"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Shoppers().Save(context.Background(), sh); err != nil {
		t.Fatal(err)
	}
	for i, offer := range []string{"offer-1", "offer-2"} {
		gw.Terms[offer] = promising.Terms{
			PromiseID: fmt.Sprintf("p-%d", i+1), Tier: "NEXT_DAY", WitnessNodeID: "fc-1", ShipBy: t0.Add(10 * time.Hour),
			DeliverByEarliest: t0.Add(20 * time.Hour), DeliverByLatest: t0.Add(30 * time.Hour), DestinationPostalPrefix: "787",
		}
	}
	api := &httpadapter.Server{
		PlaceOrder: usecases.PlaceOrder{Deps: deps}, GetOrder: usecases.GetOrder{Deps: deps}, GetOrderTracking: usecases.GetOrderTracking{Deps: deps},
		CancelOrder: usecases.CancelOrder{Deps: deps}, GetShipTo: usecases.GetShipTo{Deps: deps}, RegisterShopper: usecases.RegisterShopper{Deps: deps},
		AddSavedAddress: usecases.AddSavedAddress{Deps: deps}, GetShopper: usecases.GetShopper{Deps: deps},
		FindShopperByEmail: usecases.FindShopperByEmail{Deps: deps}, ListOrdersByShopper: usecases.ListOrdersByShopper{Deps: deps},
		NotificationPolicies: usecases.NotificationPolicies{Deps: deps},
		IdempotencyStore:     s.Idempotency(), Clock: deps.Clock, IDs: ids.Generator{},
	}
	return &fuzzRig{h: httpadapter.NewRouter(api, slog.New(slog.DiscardHandler), "")}
}

// placed places the fixture order and returns its id.
func (r *fuzzRig) placed(t *testing.T) string {
	t.Helper()
	rec, ok := r.serve("POST", "/checkout", "fuzz-placed", checkoutBody)
	var out struct {
		OrderID string `json:"orderId"`
	}
	if !ok || rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("checkout fixture failed: %v", rec)
	}
	return out.OrderID
}

// serve sends one request through the real router and returns the recorded answer.
func (r *fuzzRig) serve(method, target, key, body string) (*httptest.ResponseRecorder, bool) {
	req, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		return nil, false
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec, true
}

// isRouterDefault reports chi's own answer to a path no route matches (an empty {orderId}, say): plain
// text, not a problem document. Documented as an Observation in PBT.md (the fuzzer found it; the seed
// stays in testdata/fuzz); changing it would change the contract of an unrouted path.
func isRouterDefault(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusNotFound && rec.Body.String() == "404 page not found\n" ||
		rec.Code == http.StatusMethodNotAllowed && rec.Body.Len() == 0
}

// checkFuzzAnswer: whatever the request, the service answers with a client error or a success, never a
// 5xx, and a client error is an RFC 9457 problem document with the status it announces.
func checkFuzzAnswer(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	if rec.Code >= 500 {
		t.Fatalf("%s answered %d: %s", what, rec.Code, rec.Body.String())
	}
	if rec.Code < 400 {
		return
	}
	if isRouterDefault(rec) {
		return
	}
	var p struct {
		Status int `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Status != rec.Code ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
		t.Fatalf("%s answered %d with a body that is not its problem document: %q (%s)", what, rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}

// FuzzWriteEndpointsBody: any body on any write endpoint, with a valid, a retried or a missing
// Idempotency-Key, never produces a 5xx and always a well-formed problem on a client error.
func FuzzWriteEndpointsBody(f *testing.F) {
	f.Add(uint8(0), checkoutBody, uint8(0))
	f.Add(uint8(0), `{"shopperId":"shopper-1","pickupPointId":"node-pnt-7","lines":[{"lineNo":1,"catalogItemId":"sku-1","quantity":1}],"groups":[{"groupNo":1,"offerId":"offer-1","lineNos":[1]}]}`, uint8(0))
	f.Add(uint8(1), `{"email":"New@Example.com"}`, uint8(0))
	f.Add(uint8(2), `{"shipTo":{"name":"Ana","line1":"1 Main","city":"Austin","region":"TX","postalCode":"78701","countryCode":"US"}}`, uint8(0))
	f.Add(uint8(3), `{"reason":"changed my mind"}`, uint8(0))
	f.Add(uint8(4), `{"rows":[{"family":"GROUP_LOST","notifier":"SELLER"}]}`, uint8(0))
	f.Add(uint8(0), checkoutBody, uint8(1))
	f.Add(uint8(0), `{"shopperId":"\u0000"}`, uint8(2))
	f.Fuzz(func(t *testing.T, route uint8, body string, keyMode uint8) {
		e := newFuzzRig(t)
		order := e.placed(t)
		type target struct{ method, path string }
		routes := []target{
			{"POST", "/checkout"}, {"POST", "/shoppers"}, {"POST", "/shoppers/shopper-1/addresses"},
			{"POST", "/orders/" + order + "/cancellations"}, {"PUT", "/notification-policy"},
		}
		r := routes[int(route)%len(routes)]
		key := fmt.Sprintf("fuzz-%d", fuzzKeys.Add(1))
		switch keyMode % 3 {
		case 1: // a retry of the same request under the same key
			if rec, ok := e.serve(r.method, r.path, key, body); ok {
				checkFuzzAnswer(t, rec, r.method+" "+r.path)
			}
		case 2: // no key
			key = ""
		}
		if rec, ok := e.serve(r.method, r.path, key, body); ok {
			checkFuzzAnswer(t, rec, r.method+" "+r.path)
		}
	})
}

// FuzzReadEndpointsPathAndQuery: any path segment or query string on the read endpoints never produces
// a 5xx (an unknown order, a bad cursor or an unknown query parameter is a client error).
func FuzzReadEndpointsPathAndQuery(f *testing.F) {
	f.Add(uint8(0), "order-1", "limit=10")
	f.Add(uint8(1), "x", "shopperId=shopper-1&limit=0&cursor=abc")
	f.Add(uint8(2), strings.Repeat("a", 200), "")
	f.Add(uint8(3), "shopper-1", "after=1")
	f.Add(uint8(4), "..", "email=a%00b")
	f.Fuzz(func(t *testing.T, route uint8, segment, query string) {
		e := newFuzzRig(t)
		order := e.placed(t)
		if segment == "order-1" {
			segment = order
		}
		seg := url.PathEscape(segment)
		routes := []string{"/orders/" + seg, "/orders", "/orders/" + seg + "/tracking", "/shoppers/" + seg, "/shoppers", "/orders/" + seg + "/ship-to", "/notification-policy"}
		target := routes[int(route)%len(routes)]
		if query != "" {
			target += "?" + query
		}
		if rec, ok := e.serve("GET", target, "", ""); ok {
			checkFuzzAnswer(t, rec, "GET "+target)
		}
	})
}
