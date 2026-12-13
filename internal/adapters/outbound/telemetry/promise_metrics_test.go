package telemetry_test

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/claudioed/customer-ordering/internal/adapters/outbound/telemetry"
)

// ADR 0020: the retry and budget counters of the delivery-promise calls.
func TestPromiseRetriesAndBudgetExhaustionAreCounted(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(previous) })

	metrics, err := telemetry.NewOrderMetrics()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	metrics.PromiseRetried(ctx, "confirm", "http-503")
	metrics.PromiseRetried(ctx, "confirm", "http-503")
	metrics.PromiseRetried(ctx, "make", "timeout")
	metrics.PromiseBudgetExhausted(ctx)

	var collected metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &collected); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, scope := range collected.ScopeMetrics {
		for _, m := range scope.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok || m.Description == "" || m.Unit == "" {
				continue
			}
			for _, p := range sum.DataPoints {
				op, _ := p.Attributes.Value("operation")
				reason, _ := p.Attributes.Value("reason")
				got[m.Name+"/"+op.AsString()+"/"+reason.AsString()] = p.Value
			}
		}
	}
	want := map[string]int64{
		"ordering.delivery_promise.retries/confirm/http-503": 2,
		"ordering.delivery_promise.retries/make/timeout":     1,
		"ordering.delivery_promise.budget_exhausted//":       1,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d (all: %v)", k, got[k], v, got)
		}
	}
}
