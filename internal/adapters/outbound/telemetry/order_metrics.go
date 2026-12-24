package telemetry

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/claudioed/customer-ordering/internal/application/ports"
)

// meterName scopes this service's own instruments, keeping them distinct from
// the ones otelchi and the runtime collector register.
const meterName = "github.com/claudioed/customer-ordering"

// ordersPlacedName is the Tier 2 business metric of the context (ADR 0007, the
// fleet's standard metrics convention): every checkout attempt, by outcome.
const ordersPlacedName = "ordering.orders.placed"

// The delivery-promise resilience counters (ADR 0020).
const (
	promiseRetriesName         = "ordering.delivery_promise.retries"
	promiseBudgetExhaustedName = "ordering.delivery_promise.budget_exhausted"
)

const (
	operationKey = attribute.Key("operation")
	outcomeKey   = attribute.Key("outcome")
	reasonKey    = attribute.Key("reason")

	outcomePlaced   = "placed"
	outcomeRejected = "rejected"
)

// OrderMetrics implements ports.OrderMetrics against the global MeterProvider.
// Until Setup installs a real provider the global one is a no-op, so recording
// is cheap and safe in tests and local runs.
type OrderMetrics struct {
	counter   metric.Int64Counter
	retries   metric.Int64Counter
	exhausted metric.Int64Counter
}

var _ ports.OrderMetrics = (*OrderMetrics)(nil)

// NewOrderMetrics registers the counter. It only fails if the instrument name
// is invalid, which is a programming error, not a runtime condition. Call it
// after Setup so the instrument binds to the real MeterProvider.
func NewOrderMetrics() (*OrderMetrics, error) {
	counter, err := otel.Meter(meterName).Int64Counter(
		ordersPlacedName,
		metric.WithDescription("Checkout attempts by outcome (placed or rejected; reason says why a rejection happened, "+
			"as a problem slug such as offer-not-quotable or promise-capacity-exhausted). "+
			"A falling placed share with a rising offer-not-quotable or promise-capacity-exhausted means shoppers are refused "+
			"at checkout by delivery promising, not by their own input; a rising internal-error means the service itself is failing."),
		metric.WithUnit("{order}"),
	)
	if err != nil {
		return nil, err
	}
	retries, err := otel.Meter(meterName).Int64Counter(
		promiseRetriesName,
		metric.WithDescription("Retries the delivery-promise gateway made inside a checkout (quote, make or confirm), by operation and reason "+
			"(timeout, transport, http-429, http-502, http-503, http-504). A rising rate means delivery-promise is slow or flapping (ADR 0020)."),
		metric.WithUnit("{retry}"),
	)
	if err != nil {
		return nil, err
	}
	exhausted, err := otel.Meter(meterName).Int64Counter(
		promiseBudgetExhaustedName,
		metric.WithDescription("Checkouts whose delivery-promise budget (DELIVERY_PROMISE_BUDGET) ran out; each one answered 503 delivery-promise-unavailable with Retry-After (ADR 0020)."),
		metric.WithUnit("{checkout}"),
	)
	if err != nil {
		return nil, err
	}
	return &OrderMetrics{counter: counter, retries: retries, exhausted: exhausted}, nil
}

// PromiseRetried counts one retry of a delivery-promise call (the gateway's Observer).
func (m *OrderMetrics) PromiseRetried(ctx context.Context, operation, reason string) {
	m.retries.Add(ctx, 1, metric.WithAttributes(operationKey.String(operation), reasonKey.String(reason)))
}

// PromiseBudgetExhausted counts a checkout that spent its delivery-promise budget.
func (m *OrderMetrics) PromiseBudgetExhausted(ctx context.Context) {
	m.exhausted.Add(ctx, 1)
}

// OrderPlaced counts an order that was placed.
func (m *OrderMetrics) OrderPlaced(ctx context.Context) {
	m.counter.Add(ctx, 1, metric.WithAttributes(outcomeKey.String(outcomePlaced)))
}

// OrderRejected counts a checkout that placed no order, with the reason why.
func (m *OrderMetrics) OrderRejected(ctx context.Context, reason string) {
	m.counter.Add(ctx, 1, metric.WithAttributes(outcomeKey.String(outcomeRejected), reasonKey.String(reason)))
}
