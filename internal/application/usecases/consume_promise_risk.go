package usecases

import (
	"context"
	"time"

	"github.com/claudioed/customer-ordering/internal/application/readmodel"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

// PromiseAtRisk is the consumed delivery-promise event of the same name.
// Reason is free text (HOLD_LAPSED, PREDICTED_LATE, ... are shown as sent).
type PromiseAtRisk struct {
	PromiseID  string
	OrderID    string
	Reason     string
	DetectedAt time.Time // zero when the producer omitted it: the event time is used
}

// PromiseRiskCleared is the consumed delivery-promise event of the same name:
// an at-risk promise is CONFIRMED again on the same terms.
type PromiseRiskCleared struct {
	PromiseID     string
	OrderID       string
	GroupNo       int
	ClearedReason string
	ClearedAt     time.Time // zero when the producer omitted it: the event time is used
}

// ApplyPromiseAtRisk records the reason in the tracking view, unless the group
// already holds a newer risk fact (a risk detected before the latest clear is
// stale and does not come back).
func (c Consumer) ApplyPromiseAtRisk(ctx context.Context, m Meta, in PromiseAtRisk) error {
	return c.handle(ctx, m, func(ctx context.Context) error {
		reason := reasonOrDefault(in.Reason)
		return c.riskFact(ctx, in.OrderID, in.PromiseID, c.factTime(in.DetectedAt, m), reason)
	})
}

// ApplyPromiseRiskCleared removes the at-risk reason of the group, unless the
// group holds a risk detected after the clear: an older PromiseRiskCleared
// delivered late does not clear a newer PromiseAtRisk (detectedAt vs clearedAt;
// the producer carries no per-promise risk version).
func (c Consumer) ApplyPromiseRiskCleared(ctx context.Context, m Meta, in PromiseRiskCleared) error {
	return c.handle(ctx, m, func(ctx context.Context) error {
		return c.riskFact(ctx, in.OrderID, in.PromiseID, c.factTime(in.ClearedAt, m), "")
	})
}

// factTime is the producer's fact time, else the event time, else now.
func (c Consumer) factTime(t time.Time, m Meta) time.Time {
	if !t.IsZero() {
		return t.UTC()
	}
	return c.when(m)
}

// riskFact applies a risk fact (reason, or "" for a clear) observed at `at`
// when it is not older than the latest risk fact of the group.
func (c Consumer) riskFact(ctx context.Context, orderID, promiseID string, at time.Time, reason string) error {
	o, err := c.Orders.Get(ctx, customerorder.ID(orderID))
	if err != nil {
		return err
	}
	n, err := groupOfPromise(o, promiseID)
	if err != nil {
		return err
	}
	latest, err := c.latestRiskAt(ctx, orderID, n)
	if err != nil {
		return err
	}
	if latest.After(at) {
		c.logger().InfoContext(ctx, "stale risk fact ignored", "orderId", sanitizeLog(orderID), "groupNo", n, "cleared", reason == "")
		return nil
	}
	return c.Tracking.PatchGroupSignal(ctx, readmodel.GroupSignalPatch{OrderID: orderID, GroupNo: n, AtRiskReason: &reason, AtRiskAt: &at})
}

func (c Consumer) latestRiskAt(ctx context.Context, orderID string, groupNo int) (time.Time, error) {
	signals, err := c.Tracking.GroupSignals(ctx, orderID)
	if err != nil {
		return time.Time{}, err
	}
	for _, s := range signals {
		if s.GroupNo == groupNo {
			return s.AtRiskAt, nil
		}
	}
	return time.Time{}, nil
}
