package usecases

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/promising"
	"github.com/claudioed/customer-ordering/internal/application/views"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// changeFacts reads the facts about a group that live in the read models.
func (d Deps) changeFacts(ctx context.Context, orderID string, groupNo int) (customerorder.ChangeFacts, error) {
	var f customerorder.ChangeFacts
	signals, err := d.Tracking.GroupSignals(ctx, orderID)
	if err != nil {
		return f, err
	}
	for _, s := range signals {
		f.AtRisk = f.AtRisk || s.GroupNo == groupNo && s.AtRiskReason != ""
	}
	packages, err := d.Tracking.Packages(ctx, orderID)
	if err != nil {
		return f, err
	}
	for _, p := range packages {
		if p.GroupNo != groupNo {
			continue
		}
		f.Packages = append(f.Packages, customerorder.PackageFact{TrackingNumber: p.TrackingNumber, State: p.State})
		groups, err := d.Tracking.GroupsOfTracking(ctx, p.TrackingNumber)
		if err != nil {
			return f, err
		}
		f.Shared = f.Shared || len(groups) > 1
	}
	return f, nil
}

// laterDays asks delivery-promise, bounded by the promise budget.
func (d Deps) laterDays(ctx context.Context, promiseID string) ([]promising.LaterDay, error) {
	if d.PromiseBudget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.PromiseBudget)
		defer cancel()
	}
	return d.LaterDays.LaterDays(ctx, promiseID)
}

// latestChanges maps each group to its newest change.
func latestChanges(all []customerorder.ChangeRecord) map[int]customerorder.ChangeRecord {
	out := map[int]customerorder.ChangeRecord{}
	for _, c := range all {
		out[c.GroupNo] = c
	}
	return out
}

// GetDeliveryChangeOptions is the query of
// GET /orders/{orderId}/delivery-change-options.
type GetDeliveryChangeOptions struct{ Deps }

// Execute returns what each group can be changed to. With the policy off the
// answer names no group.
func (u GetDeliveryChangeOptions) Execute(ctx context.Context, id customerorder.ID) (views.DeliveryChangeOptions, error) {
	out := views.DeliveryChangeOptions{OrderID: string(id), Groups: []views.DeliveryChangeGroup{}}
	o, err := u.Orders.Get(ctx, id)
	if err != nil || !u.DeliveryChangesEnabled {
		return out, err
	}
	all, err := u.Changes.ListByOrder(ctx, id)
	if err != nil {
		return out, err
	}
	latest := latestChanges(all)
	for _, g := range o.Groups() {
		view, err := u.group(ctx, o, g)
		if err != nil {
			return out, err
		}
		if c, ok := latest[g.GroupNo]; ok {
			change := views.DeliveryChangeFrom(c)
			view.Change = &change
			if c.State == customerorder.DeliveryChangeStateRequested {
				view.Eligible, view.Reason, view.Days = false, "CHANGE_PENDING", []promising.LaterDay{}
			}
		}
		out.Groups = append(out.Groups, view)
	}
	return out, nil
}

func (u GetDeliveryChangeOptions) group(ctx context.Context, o *customerorder.CustomerOrder, g customerorder.GroupPromise) (views.DeliveryChangeGroup, error) {
	view := views.DeliveryChangeGroup{GroupNo: g.GroupNo, Days: []promising.LaterDay{}}
	facts, err := u.changeFacts(ctx, string(o.ID()), g.GroupNo)
	if err != nil {
		return view, err
	}
	_, reason, err := o.DeliveryChangeEligibility(g.GroupNo, facts)
	if err != nil || reason != "" {
		view.Reason = reason
		return view, err
	}
	days, err := u.laterDays(ctx, g.PromiseID)
	if err != nil {
		return view, err
	}
	if len(days) == 0 {
		view.Reason = customerorder.IneligibleNoLaterDay
		return view, nil
	}
	view.Eligible, view.Days = true, days
	return view, nil
}

// RequestDeliveryChangeInput is the command of
// POST /orders/{orderId}/delivery-changes.
type RequestDeliveryChangeInput struct {
	OrderID     customerorder.ID
	GroupNo     int
	Kind        customerorder.DeliveryChangeKind
	DeliveryDay string // LATER_DAY only
	HoldDays    int    // HOLD only
}

func (in RequestDeliveryChangeInput) validate() error {
	if in.GroupNo < 1 || in.GroupNo > customerorder.MaxNumber {
		return shared.Invalid("groupNo must be at least 1")
	}
	switch in.Kind {
	case customerorder.DeliveryChangeLaterDay:
		if _, err := time.Parse(time.DateOnly, in.DeliveryDay); err != nil || in.HoldDays != 0 {
			return shared.Invalid("LATER_DAY takes deliveryDay (YYYY-MM-DD) and no holdDays")
		}
	case customerorder.DeliveryChangeHold:
		if in.HoldDays < 1 || in.HoldDays > customerorder.MaxHoldDays || in.DeliveryDay != "" {
			return shared.Invalid("HOLD takes holdDays between 1 and %d and no deliveryDay", customerorder.MaxHoldDays)
		}
	default:
		return shared.Invalid("kind must be LATER_DAY or HOLD")
	}
	return nil
}

// RequestDeliveryChange stores a REQUESTED change and publishes
// DeliveryChangeRequested.
type RequestDeliveryChange struct{ Deps }

// Execute validates the change again and records it.
func (u RequestDeliveryChange) Execute(ctx context.Context, in RequestDeliveryChangeInput) (views.DeliveryChange, error) {
	if !u.DeliveryChangesEnabled {
		return views.DeliveryChange{}, customerorder.ErrDeliveryChangesDisabled
	}
	if err := in.validate(); err != nil {
		return views.DeliveryChange{}, err
	}
	return transact(ctx, u.UoW, commandAttempts, func(ctx context.Context) (views.DeliveryChange, error) {
		var none views.DeliveryChange
		o, err := u.Orders.Get(ctx, in.OrderID)
		if err != nil {
			return none, err
		}
		g, ok := groupByNo(o, in.GroupNo)
		if !ok {
			return none, fmt.Errorf("order %s group %d: %w", in.OrderID, in.GroupNo, ports.ErrNotFound)
		}
		numbers, err := u.eligible(ctx, o, in.GroupNo)
		if err != nil {
			return none, err
		}
		notBefore, err := u.notBefore(ctx, g, in)
		if err != nil {
			return none, err
		}
		rec, events, err := o.RequestDeliveryChange(customerorder.ChangeRequest{
			ChangeID: uuid.NewString(), GroupNo: in.GroupNo, Kind: in.Kind, NotBeforeDate: notBefore, TrackingNumbers: numbers,
		}, u.now())
		if err != nil {
			return none, err
		}
		if err := u.Changes.Save(ctx, rec); err != nil {
			return none, err
		}
		if err := u.publish(ctx, events); err != nil {
			return none, err
		}
		return views.DeliveryChangeFrom(rec), nil
	})
}

// eligible returns the group's tracking numbers, refusing a group with a
// pending change or one the table of ADR 0023 excludes.
func (u RequestDeliveryChange) eligible(ctx context.Context, o *customerorder.CustomerOrder, groupNo int) ([]string, error) {
	all, err := u.Changes.ListByOrder(ctx, o.ID())
	if err != nil {
		return nil, err
	}
	if c, ok := latestChanges(all)[groupNo]; ok && c.State == customerorder.DeliveryChangeStateRequested {
		return nil, customerorder.ErrDeliveryChangePending
	}
	facts, err := u.changeFacts(ctx, string(o.ID()), groupNo)
	if err != nil {
		return nil, err
	}
	numbers, reason, err := o.DeliveryChangeEligibility(groupNo, facts)
	if err == nil && reason != "" {
		err = customerorder.NotEligible(groupNo, reason)
	}
	return numbers, err
}

// notBefore resolves the requested date and checks delivery-promise offers it.
func (u RequestDeliveryChange) notBefore(ctx context.Context, g customerorder.GroupPromise, in RequestDeliveryChangeInput) (string, error) {
	days, err := u.laterDays(ctx, g.PromiseID)
	if err != nil {
		return "", err
	}
	if len(days) == 0 {
		return "", customerorder.NotEligible(g.GroupNo, customerorder.IneligibleNoLaterDay)
	}
	want := in.DeliveryDay
	if in.Kind == customerorder.DeliveryChangeHold {
		want = holdDate(g, days[0].TimeZone, in.HoldDays)
	}
	if !slices.ContainsFunc(days, func(d promising.LaterDay) bool { return d.DeliveryDay == want }) {
		return "", fmt.Errorf("%w: %s", customerorder.ErrDeliveryChangeDayUnavailable, want)
	}
	return want, nil
}

// holdDate is the promised local day plus days, in the group's zone, else in
// the zone delivery-promise answered, else UTC.
func holdDate(g customerorder.GroupPromise, fallbackZone string, days int) string {
	zone := g.TimeZone
	if zone == "" {
		zone = fallbackZone
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc = time.UTC
	}
	return g.DeliverByLatest.In(loc).AddDate(0, 0, days).Format(time.DateOnly)
}

func groupByNo(o *customerorder.CustomerOrder, groupNo int) (customerorder.GroupPromise, bool) {
	for _, g := range o.Groups() {
		if g.GroupNo == groupNo {
			return g, true
		}
	}
	return customerorder.GroupPromise{}, false
}

// DeliveryHoldAnswer is last-mile-delivery's DeliveryHoldAccepted or
// DeliveryHoldRefused.
type DeliveryHoldAnswer struct {
	ChangeID     string
	OrderID      string
	AssignmentID string
	GroupNo      int
	Accepted     bool
	Reason       string // refusals only
}

// ApplyDeliveryHoldAnswer answers the pending change and publishes
// DeliveryChangeApplied or DeliveryChangeRefused. An unknown change, an answer
// naming another group or an answered change is skipped.
func (c Consumer) ApplyDeliveryHoldAnswer(ctx context.Context, m Meta, in DeliveryHoldAnswer) error {
	return c.handle(ctx, m, func(ctx context.Context) error {
		// The order first: it is the row every writer of the order locks.
		o, err := c.Orders.Get(ctx, customerorder.ID(in.OrderID))
		if err != nil {
			return err
		}
		rec, err := c.Changes.Get(ctx, in.ChangeID)
		if err != nil {
			return err
		}
		if rec.OrderID != o.ID() || rec.GroupNo != in.GroupNo || rec.AssignmentID != in.AssignmentID {
			return fmt.Errorf("%w: the answer does not match change %q", customerorder.ErrUnknownGroup, in.ChangeID)
		}
		var events []shared.Event
		if in.Accepted {
			events = rec.Apply(o.Version(), c.now())
		} else {
			events = rec.Refuse(in.Reason, o.Version(), c.now())
		}
		if len(events) == 0 {
			return nil
		}
		if err := c.Changes.Save(ctx, rec); err != nil {
			return err
		}
		return c.publish(ctx, events)
	})
}
