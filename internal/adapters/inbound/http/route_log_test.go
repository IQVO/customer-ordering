package http_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/claudioed/customer-ordering/internal/adapters/inbound/http"
)

// A 5xx is logged by route pattern: the raw path holds the order id.
func TestInternalErrorLogsTheRouteNotThePath(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	r := chi.NewRouter()
	r.Get("/orders/{orderId}", func(w nethttp.ResponseWriter, req *nethttp.Request) {
		http.WriteError(w, req, errors.New("boom"))
	})
	req := httptest.NewRequestWithContext(context.Background(), nethttp.MethodGet, "/orders/order-4711", nil)
	r.ServeHTTP(httptest.NewRecorder(), req)

	if out := buf.String(); strings.Contains(out, "order-4711") || !strings.Contains(out, "/orders/{orderId}") {
		t.Errorf("log = %s", out)
	}
}
