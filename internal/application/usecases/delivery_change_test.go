package usecases

import (
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

func TestHoldDateIsThePromisedLocalDayPlusDays(t *testing.T) {
	latest := time.Date(2026, 10, 24, 2, 0, 0, 0, time.UTC) // 23 Oct in Chicago
	for _, c := range []struct{ group, fallback, want string }{
		{"America/Chicago", "UTC", "2026-10-25"},
		{"", "America/Chicago", "2026-10-25"},
		{"", "", "2026-10-26"},
		{"Not/AZone", "America/Chicago", "2026-10-26"},
	} {
		got := holdDate(customerorder.GroupPromise{DeliverByLatest: latest, TimeZone: c.group}, c.fallback, 2)
		if got != c.want {
			t.Fatalf("zone %q/%q: %s, want %s", c.group, c.fallback, got, c.want)
		}
	}
}

func TestDeliveryChangeInputValidation(t *testing.T) {
	later := func(day string, hold int) RequestDeliveryChangeInput {
		return RequestDeliveryChangeInput{GroupNo: 1, Kind: customerorder.DeliveryChangeLaterDay, DeliveryDay: day, HoldDays: hold}
	}
	held := func(day string, hold int) RequestDeliveryChangeInput {
		return RequestDeliveryChangeInput{GroupNo: 1, Kind: customerorder.DeliveryChangeHold, DeliveryDay: day, HoldDays: hold}
	}
	for name, c := range map[string]struct {
		in RequestDeliveryChangeInput
		ok bool
	}{
		"later day":           {later("2026-10-24", 0), true},
		"later day no date":   {later("", 0), false},
		"later day with hold": {later("2026-10-24", 1), false},
		"hold one":            {held("", 1), true},
		"hold seven":          {held("", 7), true},
		"hold zero":           {held("", 0), false},
		"hold eight":          {held("", 8), false},
		"hold with a day":     {held("2026-10-24", 1), false},
		"no group":            {RequestDeliveryChangeInput{Kind: customerorder.DeliveryChangeHold, HoldDays: 1}, false},
		"largest group":       {RequestDeliveryChangeInput{GroupNo: customerorder.MaxNumber, Kind: customerorder.DeliveryChangeHold, HoldDays: 1}, true},
		"group above the cap": {RequestDeliveryChangeInput{GroupNo: customerorder.MaxNumber + 1, Kind: customerorder.DeliveryChangeHold, HoldDays: 1}, false},
		"unknown kind":        {RequestDeliveryChangeInput{GroupNo: 1, Kind: "SOONER"}, false},
	} {
		if err := c.in.validate(); (err == nil) != c.ok {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
