package bdd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cucumber/godog"

	"github.com/claudioed/customer-ordering/internal/application/promising"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
	"github.com/claudioed/customer-ordering/internal/application/views"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/notice"
)

func (w *world) requestChange(in usecases.RequestDeliveryChangeInput) error {
	in.OrderID = customerorder.ID(w.orderID)
	_, w.lastErr = usecases.RequestDeliveryChange{Deps: w.deps}.Execute(context.Background(), in)
	return nil
}

func (w *world) changeGroup(groupNo int) (views.DeliveryChangeGroup, error) {
	deps := w.deps
	deps.DeliveryChangesEnabled = true
	options, err := usecases.GetDeliveryChangeOptions{Deps: deps}.Execute(context.Background(), customerorder.ID(w.orderID))
	if err != nil {
		return views.DeliveryChangeGroup{}, err
	}
	for _, g := range options.Groups {
		if g.GroupNo == groupNo {
			return g, nil
		}
	}
	return views.DeliveryChangeGroup{}, fmt.Errorf("no options for group %d", groupNo)
}

func (w *world) answerHold(eventID string, accepted bool, reason string) error {
	all, err := w.store.Changes().ListByOrder(context.Background(), customerorder.ID(w.orderID))
	if err != nil || len(all) == 0 {
		return fmt.Errorf("no change to answer: %w", errors.Join(err, errors.New("empty")))
	}
	c := all[len(all)-1]
	return w.consumer().ApplyDeliveryHoldAnswer(context.Background(), usecases.Meta{EventID: eventID, Type: "DeliveryHold"}, usecases.DeliveryHoldAnswer{
		ChangeID: c.ChangeID, OrderID: w.orderID, GroupNo: c.GroupNo, AssignmentID: c.AssignmentID, Accepted: accepted, Reason: reason,
	})
}

func (w *world) changeEvents() []string {
	names := []string{}
	for _, e := range w.store.Outbox().Events() {
		if strings.HasPrefix(e.EventName(), "DeliveryChange") {
			names = append(names, e.EventName())
		}
	}
	return names
}

func registerDeliveryChange(sc *godog.ScenarioContext, w *world) {
	sc.Step(`^delivery changes are allowed$`, func() error { w.deps.DeliveryChangesEnabled = true; return nil })
	sc.Step(`^delivery-promise offers (\d+) later days for group (\d+)$`, func(n, group int) error {
		var days []promising.LaterDay
		for i := 1; i <= n; i++ {
			// The promised window of the fixture ends 30h after t0.
			day := t0.Add(30*time.Hour).AddDate(0, 0, i)
			days = append(days, promising.LaterDay{DeliveryDay: day.Format(time.DateOnly), WindowStart: day.Format(time.RFC3339), WindowEnd: day.Format(time.RFC3339), TimeZone: "UTC"})
		}
		w.gw.Days = map[string][]promising.LaterDay{fmt.Sprintf("p-%d", group): days}
		return nil
	})
	sc.Step(`^the shopper moves group (\d+) to later day (\d+)$`, func(group, i int) error {
		return w.requestChange(usecases.RequestDeliveryChangeInput{
			GroupNo: group, Kind: customerorder.DeliveryChangeLaterDay, DeliveryDay: w.gw.Days[fmt.Sprintf("p-%d", group)][i-1].DeliveryDay,
		})
	})
	sc.Step(`^the shopper holds group (\d+) for (\d+) days$`, func(group, days int) error {
		return w.requestChange(usecases.RequestDeliveryChangeInput{GroupNo: group, Kind: customerorder.DeliveryChangeHold, HoldDays: days})
	})
	sc.Step(`^the delivery change is refused with "([^"]*)"$`, func(want string) error {
		if w.lastErr == nil || !strings.Contains(w.lastErr.Error(), want) {
			return fmt.Errorf("error = %s, want %q", fmt.Sprint(w.lastErr), want)
		}
		return nil
	})
	sc.Step(`^no delivery change is offered$`, func() error {
		options, err := usecases.GetDeliveryChangeOptions{Deps: w.deps}.Execute(context.Background(), customerorder.ID(w.orderID))
		if err != nil || len(options.Groups) != 0 {
			return fmt.Errorf("options = %+v: %w", options, errors.Join(err, errors.New("want none")))
		}
		return nil
	})
	sc.Step(`^group (\d+) can be moved to (\d+) later days$`, func(group, n int) error {
		g, err := w.changeGroup(group)
		if err != nil || !g.Eligible || len(g.Days) != n {
			return fmt.Errorf("group = %+v, error %s", g, fmt.Sprint(err))
		}
		return nil
	})
	sc.Step(`^the delivery change of group (\d+) is "([^"]*)"$`, func(group int, state string) error {
		g, err := w.changeGroup(group)
		if err != nil || g.Change == nil || g.Change.State != state {
			return fmt.Errorf("group = %+v, error %s; want state %s (last %s)", g, fmt.Sprint(err), state, fmt.Sprint(w.lastErr))
		}
		return nil
	})
	sc.Step(`^last-mile-delivery accepts the hold twice$`, func() error {
		return errors.Join(w.answerHold("hold-1", true, ""), w.answerHold("hold-2", true, ""))
	})
	sc.Step(`^last-mile-delivery refuses the hold with "([^"]*)"$`, func(reason string) error { return w.answerHold("hold-1", false, reason) })
	sc.Step(`^no delivery change event was published$`, func() error {
		if got := w.changeEvents(); len(got) != 0 {
			return fmt.Errorf("published %v", got)
		}
		return nil
	})
	sc.Step(`^the delivery change events are "([^"]*)"$`, func(want string) error {
		if got := strings.Join(w.changeEvents(), ","); got != want {
			return fmt.Errorf("published %q, want %q", got, want)
		}
		return nil
	})
	registerCustomerRequested(sc, w)
}

func registerCustomerRequested(sc *godog.ScenarioContext, w *world) {
	sc.Step(`^the shopper notice policy tells about delays$`, func() error {
		w.deps.Policies = w.store.Policies()
		var rows []notice.Row
		for _, r := range notice.DefaultRows() {
			if r.Family == notice.FamilyDelayExpected {
				r.Notifier = notice.NotifierMarketplace
			}
			rows = append(rows, r)
		}
		_, err := usecases.NotificationPolicies{Deps: w.deps}.Publish(context.Background(), rows)
		return err
	})
	sc.Step(`^delivery-promise revises the promise of group (\d+) because "([^"]*)"$`, func(group int, reason string) error {
		later := t0.Add(54 * time.Hour)
		return w.consumer().ApplyPromiseRevised(context.Background(), w.meta("PromiseRevised"), usecases.PromiseRevised{
			PromiseID: fmt.Sprintf("p-%d", group), OrderID: w.orderID, RevisionNo: 1,
			DeliverByEarliest: t0.Add(44 * time.Hour), DeliverByLatest: later, Reason: reason,
		})
	})
	sc.Step(`^(\d+) delay notices were decided$`, func(n int) error {
		got := 0
		for _, e := range w.store.Outbox().Events() {
			if e.EventName() == "ShopperNoticeDecided" {
				got++
			}
		}
		if got != n {
			return fmt.Errorf("decided %d notices, want %d", got, n)
		}
		return nil
	})
}
