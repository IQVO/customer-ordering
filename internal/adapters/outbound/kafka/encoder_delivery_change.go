package kafka

import (
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// deliveryChangeData is the `data` of the three DeliveryChange events (ADR
// 0023). Reason is set on DeliveryChangeRefused only.
type deliveryChangeData struct {
	ChangeID        string   `json:"changeId"`
	OrderID         string   `json:"orderId"`
	GroupNo         int      `json:"groupNo"`
	PromiseID       string   `json:"promiseId"`
	AssignmentID    string   `json:"assignmentId"`
	Kind            string   `json:"kind"`
	NotBeforeDate   string   `json:"notBeforeDate"`
	TrackingNumbers []string `json:"trackingNumbers"`
	Reason          string   `json:"reason,omitempty"`
}

// deliveryChangePayload is the payload of a DeliveryChange event, false for
// any other event.
func deliveryChangePayload(ev shared.Event) (deliveryChangeData, bool) {
	switch e := ev.(type) {
	case customerorder.DeliveryChangeRequested:
		return deliveryChange(e.DeliveryChange, ""), true
	case customerorder.DeliveryChangeApplied:
		return deliveryChange(e.DeliveryChange, ""), true
	case customerorder.DeliveryChangeRefused:
		return deliveryChange(e.DeliveryChange, e.Reason), true
	}
	return deliveryChangeData{}, false
}

func deliveryChange(c customerorder.DeliveryChange, reason string) deliveryChangeData {
	return deliveryChangeData{
		ChangeID: c.ChangeID, OrderID: string(c.OrderID), GroupNo: c.GroupNo, PromiseID: c.PromiseID, AssignmentID: c.AssignmentID,
		Kind: string(c.Kind), NotBeforeDate: c.NotBeforeDate, TrackingNumbers: append([]string{}, c.TrackingNumbers...), Reason: reason,
	}
}
