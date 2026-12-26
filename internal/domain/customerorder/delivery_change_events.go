package customerorder

import "github.com/claudioed/customer-ordering/internal/domain/shared"

// The delivery-change facts of ADR 0023. They are the producer contract only:
// nothing raises them yet.

// DeliveryChangeKind is what the shopper asked for.
type DeliveryChangeKind string

// The two kinds of ADR 0023. Both are one mechanism: a notBeforeDate.
const (
	DeliveryChangeLaterDay DeliveryChangeKind = "LATER_DAY"
	DeliveryChangeHold     DeliveryChangeKind = "HOLD"
)

// DeliveryChange identifies one requested change of one shipment group. It
// carries ids, a date and codes only: no address, no shopper, no money.
type DeliveryChange struct {
	OrderID      ID
	ChangeID     string
	GroupNo      int
	PromiseID    string
	AssignmentID string
	Kind         DeliveryChangeKind
	// NotBeforeDate is the station local calendar date (YYYY-MM-DD).
	NotBeforeDate string
	// TrackingNumbers is empty while no package of the group is labelled.
	TrackingNumbers []string
}

// Entity returns "customerorder".
func (DeliveryChange) Entity() string { return entity }

// SubjectID returns the orderId.
func (c DeliveryChange) SubjectID() string { return string(c.OrderID) }

// DeliveryChangeRequested asks last-mile-delivery to hold the group.
type DeliveryChangeRequested struct {
	shared.Header
	DeliveryChange
}

// EventName returns "DeliveryChangeRequested".
func (DeliveryChangeRequested) EventName() string { return "DeliveryChangeRequested" }

// DeliveryChangeApplied says the hold was accepted.
type DeliveryChangeApplied struct {
	shared.Header
	DeliveryChange
}

// EventName returns "DeliveryChangeApplied".
func (DeliveryChangeApplied) EventName() string { return "DeliveryChangeApplied" }

// DeliveryChangeRefused says the change will not happen.
type DeliveryChangeRefused struct {
	shared.Header
	DeliveryChange
	// Reason is an UPPER_SNAKE code, an open set.
	Reason string
}

// EventName returns "DeliveryChangeRefused".
func (DeliveryChangeRefused) EventName() string { return "DeliveryChangeRefused" }

var (
	_ shared.Event = DeliveryChangeRequested{}
	_ shared.Event = DeliveryChangeApplied{}
	_ shared.Event = DeliveryChangeRefused{}
)
