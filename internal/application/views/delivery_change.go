package views

import (
	"github.com/claudioed/customer-ordering/internal/application/promising"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

// DeliveryChange is one requested change and its answer (ADR 0023).
type DeliveryChange struct {
	ChangeID      string
	OrderID       string
	GroupNo       int
	Kind          string
	NotBeforeDate string
	State         string
	Reason        string
}

// DeliveryChangeFrom builds the view of a stored change.
func DeliveryChangeFrom(c customerorder.ChangeRecord) DeliveryChange {
	return DeliveryChange{
		ChangeID: c.ChangeID, OrderID: string(c.OrderID), GroupNo: c.GroupNo, Kind: string(c.Kind),
		NotBeforeDate: c.NotBeforeDate, State: string(c.State), Reason: c.Reason,
	}
}

// DeliveryChangeGroup is what one shipment group can be changed to.
type DeliveryChangeGroup struct {
	GroupNo  int
	Eligible bool
	Reason   string // why not, when not eligible
	Days     []promising.LaterDay
	Change   *DeliveryChange // the newest change of the group
}

// DeliveryChangeOptions is the answer of delivery-change-options.
type DeliveryChangeOptions struct {
	OrderID string
	Groups  []DeliveryChangeGroup
}
