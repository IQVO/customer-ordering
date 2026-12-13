package bdd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/cucumber/godog"

	"github.com/claudioed/customer-ordering/internal/adapters/outbound/deliverypromise"
	"github.com/claudioed/customer-ordering/internal/application/promising"
)

// flakyPromiseAPI is delivery-promise as the REAL gateway sees it over HTTP
// (ADR 0020): the first attempt of every call, told by its Idempotency-Key,
// answers 503; the next ones are forwarded to the scripted in-memory gateway.
type flakyPromiseAPI struct {
	mu       sync.Mutex
	attempts map[string]int
}

func (f *flakyPromiseAPI) attempt(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attempts[key]++
	return f.attempts[key]
}

func (w *world) startFlakyPromiseAPI() *flakyPromiseAPI {
	f := &flakyPromiseAPI{attempts: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if f.attempt(r.Header.Get("Idempotency-Key")) == 1 {
			rw.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var body struct {
			OfferID string `json:"offerId"`
			OrderID string `json:"orderId"`
			GroupNo int    `json:"groupNo"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rw.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/confirmations") {
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/promises/"), "/confirmations")
			if err := w.gw.ConfirmPromise(r.Context(), id, body.OrderID, body.GroupNo); err != nil {
				rw.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = rw.Write([]byte(`{}`))
			return
		}
		key := r.Header.Get("Idempotency-Key")
		order, group, _ := strings.Cut(key, ":")
		var groupNo int
		_, _ = fmt.Sscanf(group, "%d", &groupNo)
		t, err := w.gw.MakePromise(r.Context(), promising.MakeRequest{OrderID: order, GroupNo: groupNo, OfferID: body.OfferID})
		if err != nil {
			rw.WriteHeader(http.StatusConflict)
			return
		}
		rw.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(rw).Encode(promiseJSON(t))
	}))
	w.flakySrv = srv
	return f
}

func promiseJSON(t promising.Terms) map[string]any {
	return map[string]any{
		"promiseId": t.PromiseID, "destinationPostalPrefix": t.DestinationPostalPrefix,
		"terms": map[string]any{
			"tier": t.Tier, "shipBy": t.ShipBy, "deliverByEarliest": t.DeliverByEarliest, "deliverByLatest": t.DeliverByLatest, "timeZone": t.TimeZone,
		},
		"witnessPath": map[string]any{"nodeId": t.WitnessNodeID},
	}
}

// registerFlakyPromiseSteps is the "flaky then OK" rule of ADR 0020.
func registerFlakyPromiseSteps(sc *godog.ScenarioContext, w *world) {
	var api *flakyPromiseAPI
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.flakySrv != nil {
			w.flakySrv.Close()
		}
		return ctx, nil
	})
	sc.Step(`^delivery-promise fails the first attempt of every call with 503$`, func() error {
		api = w.startFlakyPromiseAPI()
		w.deps.Promises = deliverypromise.New(w.flakySrv.URL, nil, deliverypromise.WithRetries(2),
			deliverypromise.WithSleeper(func(context.Context, time.Duration) error { return nil }))
		return nil
	})
	sc.Step(`^every delivery-promise call was attempted twice under one Idempotency-Key$`, func() error {
		api.mu.Lock()
		defer api.mu.Unlock()
		if len(api.attempts) != 4 { // make and confirm of two groups
			return fmt.Errorf("want 4 distinct Idempotency-Keys, got %v", api.attempts)
		}
		for key, n := range api.attempts {
			if n != 2 {
				return fmt.Errorf("key %s was attempted %d times, want 2", key, n)
			}
		}
		return nil
	})
}
