package usecases

import (
	"context"
	"time"

	"github.com/claudioed/customer-ordering/internal/application/readmodel"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/notice"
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

// reasonDisruption is the delivery-promise risk reason of a declared
// disruption; it alone decides a shopper notice (ADR 0024).
const reasonDisruption = "DISRUPTION"

// ApplyPromiseAtRisk records the reason in the tracking view, unless the group
// already holds a newer risk fact (a risk detected before the latest clear is
// stale and does not come back). A group that turns at risk by a disruption also
// decides the DISRUPTION_DELAY notice (ADR 0024).
func (c Consumer) ApplyPromiseAtRisk(ctx context.Context, m Meta, in PromiseAtRisk) error {
	return c.handle(ctx, m, func(ctx context.Context) error {
		reason := reasonOrDefault(in.Reason)
		at := c.factTime(in.DetectedAt, m)
		change, err := c.riskFact(ctx, in.OrderID, in.PromiseID, at, reason)
		if err != nil || !change.startsDisruption(reason) {
			return err
		}
		return c.publishNotices(ctx, c.when(m), notice.FamilyDisruptionDelay, notice.DisruptionFact(reason, at),
			[]groupTarget{{orderID: in.OrderID, groupNo: change.groupNo}})
	})
}

// ApplyPromiseRiskCleared removes the at-risk reason of the group, unless the
// group holds a risk detected after the clear: an older PromiseRiskCleared
// delivered late does not clear a newer PromiseAtRisk (detectedAt vs clearedAt;
// the producer carries no per-promise risk version).
func (c Consumer) ApplyPromiseRiskCleared(ctx context.Context, m Meta, in PromiseRiskCleared) error {
	return c.handle(ctx, m, func(ctx context.Context) error {
		_, err := c.riskFact(ctx, in.OrderID, in.PromiseID, c.factTime(in.ClearedAt, m), "")
		return err
	})
}

// factTime is the producer's fact time, else the event time, else now.
func (c Consumer) factTime(t time.Time, m Meta) time.Time {
	if !t.IsZero() {
		return t.UTC()
	}
	return c.when(m)
}

// riskChange is the effect of one risk fact on a group.
type riskChange struct {
	applied  bool // false: the fact was stale
	groupNo  int
	previous string // the at-risk reason before the fact, "" when not at risk
}

// startsDisruption reports whether the fact turned the group at risk by a
// disruption: a repeat while it already is one tells the shopper nothing new.
func (r riskChange) startsDisruption(reason string) bool {
	return r.applied && reason == reasonDisruption && r.previous != reasonDisruption
}

// riskFact applies a risk fact (reason, or "" for a clear) observed at `at`
// when it is not older than the latest risk fact of the group.
func (c Consumer) riskFact(ctx context.Context, orderID, promiseID string, at time.Time, reason string) (riskChange, error) {
	o, err := c.Orders.Get(ctx, customerorder.ID(orderID))
	if err != nil {
		return riskChange{}, err
	}
	n, err := groupOfPromise(o, promiseID)
	if err != nil {
		return riskChange{}, err
	}
	latest, err := c.latestRisk(ctx, orderID, n)
	if err != nil {
		return riskChange{}, err
	}
	if latest.AtRiskAt.After(at) {
		c.logger().InfoContext(ctx, "stale risk fact ignored", "orderId", sanitizeLog(orderID), "groupNo", n, "cleared", reason == "")
		return riskChange{}, nil
	}
	err = c.Tracking.PatchGroupSignal(ctx, readmodel.GroupSignalPatch{OrderID: orderID, GroupNo: n, AtRiskReason: &reason, AtRiskAt: &at})
	return riskChange{applied: true, groupNo: n, previous: latest.AtRiskReason}, err
}

// latestRisk returns the group's signal row, zero when there is none.
func (c Consumer) latestRisk(ctx context.Context, orderID string, groupNo int) (readmodel.GroupSignal, error) {
	signals, err := c.Tracking.GroupSignals(ctx, orderID)
	if err != nil {
		return readmodel.GroupSignal{}, err
	}
	for _, s := range signals {
		if s.GroupNo == groupNo {
			return s, nil
		}
	}
	return readmodel.GroupSignal{}, nil
}
