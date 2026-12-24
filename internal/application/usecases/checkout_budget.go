package usecases

import (
	"context"
	"errors"
	"fmt"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

// budgetMetrics is the optional second interface of Deps.Metrics (ADR 0020):
// a Metrics that also implements it counts the checkouts whose delivery-promise
// budget ran out.
type budgetMetrics interface {
	PromiseBudgetExhausted(ctx context.Context)
}

// promiseGroupsWithinBudget is promiseGroups under the checkout-wide deadline
// Deps.PromiseBudget (ADR 0020): every make and confirm of every group, with the
// gateway's retries, shares it, so the answer comes after at most the budget
// instead of 2N per-call timeouts. A spent budget is ports.ErrPromiseUnavailable
// like any other outage; a confirm in flight when it ends has an unknown
// outcome and is compensated like one. A client that went away
// (the parent context) is not a spent budget.
func (u PlaceOrder) promiseGroupsWithinBudget(ctx context.Context, in PlaceOrderInput) ([]customerorder.GroupInput, error) {
	if u.PromiseBudget <= 0 {
		return u.promiseGroups(ctx, in)
	}
	budget, cancel := context.WithTimeout(ctx, u.PromiseBudget)
	defer cancel()
	groups, err := u.promiseGroups(budget, in)
	if err != nil && ctx.Err() == nil && errors.Is(budget.Err(), context.DeadlineExceeded) && errors.Is(err, ports.ErrPromiseUnavailable) {
		u.logger().WarnContext(ctx, "delivery-promise budget of the checkout spent; the shopper retries with the same Idempotency-Key",
			"orderId", sanitizeLog(string(in.OrderID)), "budget", u.PromiseBudget.String(), "groups", len(in.Groups))
		if m, ok := u.Metrics.(budgetMetrics); ok {
			m.PromiseBudgetExhausted(ctx)
		}
	}
	return groups, err
}

// budgetSpent is ports.ErrPromiseUnavailable when ctx has ended, so the next
// call is not even sent.
func budgetSpent(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ports.ErrPromiseUnavailable, context.Cause(ctx))
}

// unavailableOnDeadline makes a bare deadline error ports.ErrPromiseUnavailable
// (the gateway already does; a gateway that returns ctx.Err() as is does not).
func unavailableOnDeadline(err error) error {
	if errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ports.ErrPromiseUnavailable) {
		return fmt.Errorf("%w: %w", ports.ErrPromiseUnavailable, err)
	}
	return err
}
