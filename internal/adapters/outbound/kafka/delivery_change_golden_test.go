package kafka_test

import (
	"testing"

	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

func TestDeliveryChangeGoldens(t *testing.T) {
	header := shared.Header{Version: 3, At: t0}
	change := customerorder.DeliveryChange{
		OrderID: "7a1e6c52-0d2b-4f0e-9d6a-5c6f1b8e2a10", ChangeID: "c-9001", GroupNo: 1, PromiseID: "p-1001",
		AssignmentID: "a-5001", Kind: customerorder.DeliveryChangeLaterDay, NotBeforeDate: "2026-10-26",
		TrackingNumbers: []string{"TRK-1"},
	}
	// The hold of a group with no label yet: the array is present and empty.
	unlabelled := change
	unlabelled.Kind, unlabelled.TrackingNumbers = customerorder.DeliveryChangeHold, nil

	for _, ev := range []shared.Event{
		customerorder.DeliveryChangeRequested{Header: header, DeliveryChange: unlabelled},
		customerorder.DeliveryChangeApplied{Header: header, DeliveryChange: change},
		customerorder.DeliveryChangeRefused{Header: header, DeliveryChange: change, Reason: "ALREADY_AT_STATION"},
	} {
		t.Run(ev.EventName(), func(t *testing.T) {
			msg := encodeOne(t, ev)
			assertGolden(t, ev.EventName(), msg.Value)
			assertEnvelope(t, msg, ev.EventName())
		})
	}
}
