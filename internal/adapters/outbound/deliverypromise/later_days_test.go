package deliverypromise

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/promising"
)

func TestLaterDaysReadsTheRoute(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/promises/p%2F1/later-days" || r.Header.Get("Idempotency-Key") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"days":[{"deliveryDay":"2026-10-24","windowStart":"2026-10-24T09:00:00-05:00","windowEnd":"2026-10-24T22:00:00Z","timeZone":"America/Chicago"},{"deliveryDay":"soon"}]}`))
	}))
	t.Cleanup(srv.Close)
	got, err := New(srv.URL, nil).LaterDays(context.Background(), "p/1")
	want := []promising.LaterDay{{DeliveryDay: "2026-10-24", WindowStart: "2026-10-24T14:00:00Z", WindowEnd: "2026-10-24T22:00:00Z", TimeZone: "America/Chicago"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("days = %+v, %v", got, err)
	}
}

func TestLaterDaysFailures(t *testing.T) {
	g := serveAnswer(t, http.StatusNotFound, "application/problem+json", fixture(t, "problem-not-found.json"))
	if got, err := g.LaterDays(context.Background(), "p-1"); err != nil || len(got) != 0 {
		t.Fatalf("unknown promise = %+v, %v", got, err)
	}
	g = serveAnswer(t, http.StatusInternalServerError, "application/problem+json", "{}")
	if _, err := g.LaterDays(context.Background(), "p-1"); !errors.Is(err, ports.ErrPromiseUnavailable) {
		t.Fatalf("err = %v", err)
	}
}
