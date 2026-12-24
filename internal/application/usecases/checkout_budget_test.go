package usecases_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
)

// ADR 0020: one checkout-wide deadline over every delivery-promise call.

// budgetMetrics counts the exhausted budgets next to the placed/rejected counts.
type budgetMetrics struct {
	exhausted int
	reasons   []string
}

func (m *budgetMetrics) OrderPlaced(context.Context) {}
func (m *budgetMetrics) OrderRejected(_ context.Context, reason string) {
	m.reasons = append(m.reasons, reason)
}
func (m *budgetMetrics) PromiseBudgetExhausted(context.Context) { m.exhausted++ }

func TestASpentBudgetStopsTheCheckoutAsUnavailableAndCompensates(t *testing.T) {
	f := newFx(t)
	m := &budgetMetrics{}
	f.deps.Metrics = m
	f.deps.PromiseBudget = 20 * time.Millisecond
	f.gw.OnConfirm = func(promiseID string) {
		if promiseID == "p-1" {
			time.Sleep(60 * time.Millisecond) // the first confirm eats the budget
		}
	}
	_, err := usecases.PlaceOrder{Deps: f.deps}.Execute(bg(), checkout("order-1"))
	if !errors.Is(err, ports.ErrPromiseUnavailable) {
		t.Fatalf("err = %v, want ErrPromiseUnavailable", err)
	}
	if got := len(f.gw.Confirmed()); got != 1 {
		t.Fatalf("no confirm may be sent after the budget: %d confirms", got)
	}
	assertCancelled(t, f.gw.Cancelled(), cancelCall("p-1", 1)) // the second group was never sent
	if m.exhausted != 1 || len(m.reasons) != 1 || m.reasons[0] != "delivery-promise-unavailable" {
		t.Fatalf("metrics = %+v", m)
	}
	if f.store.Counts().Orders != 0 || f.store.Counts().OutboxEvents != 0 {
		t.Fatalf("nothing may be stored: %+v", f.store.Counts())
	}
}

func TestABareDeadlineErrorFromTheGatewayIsUnavailable(t *testing.T) {
	f := newFx(t)
	f.deps.PromiseBudget = time.Minute
	f.gw.MakeErr["offer-1"] = fmt.Errorf("post: %w", context.DeadlineExceeded)
	_, err := usecases.PlaceOrder{Deps: f.deps}.Execute(bg(), checkout("order-1"))
	if !errors.Is(err, ports.ErrPromiseUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestAConfirmOfUnknownOutcomeAfterRetriesStillCompensatesTheFailedGroup(t *testing.T) {
	f := newFx(t)
	f.deps.PromiseBudget = time.Minute
	f.gw.ConfirmErr["p-2"] = fmt.Errorf("%w: %w", ports.ErrPromiseUnavailable, errors.New("503 after 3 attempts"))
	_, err := usecases.PlaceOrder{Deps: f.deps}.Execute(bg(), checkout("order-1"))
	if !errors.Is(err, ports.ErrPromiseUnavailable) {
		t.Fatalf("err = %v", err)
	}
	assertCancelled(t, f.gw.Cancelled(), cancelCall("p-1", 1), cancelCall("p-2", 2))
}

func TestAClientThatLeftIsNotASpentBudget(t *testing.T) {
	f := newFx(t)
	m := &budgetMetrics{}
	f.deps.Metrics = m
	f.deps.PromiseBudget = time.Minute
	ctx, cancel := context.WithCancel(bg())
	cancel()
	_, err := usecases.PlaceOrder{Deps: f.deps}.Execute(ctx, checkout("order-1"))
	if !errors.Is(err, ports.ErrPromiseUnavailable) || m.exhausted != 0 {
		t.Fatalf("err = %v, exhausted = %d", err, m.exhausted)
	}
}

func TestACheckoutInsideTheBudgetIsPlacedAndCountsNoExhaustion(t *testing.T) {
	f := newFx(t)
	m := &budgetMetrics{}
	f.deps.Metrics = m
	f.deps.PromiseBudget = time.Minute
	if _, err := (usecases.PlaceOrder{Deps: f.deps}).Execute(bg(), checkout("order-1")); err != nil {
		t.Fatal(err)
	}
	if m.exhausted != 0 {
		t.Fatalf("exhausted = %d", m.exhausted)
	}
}
