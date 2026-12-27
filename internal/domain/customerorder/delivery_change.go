package customerorder

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"time"

	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// The refusals of a delivery change (ADR 0023).
var (
	// ErrDeliveryChangesDisabled: DELIVERY_CHANGE_POLICY is off (409 delivery-changes-disabled).
	ErrDeliveryChangesDisabled = errors.New("delivery changes are disabled")
	// ErrDeliveryChangeNotEligible: the group can not be changed (409 delivery-change-not-eligible).
	ErrDeliveryChangeNotEligible = errors.New("delivery change not eligible")
	// ErrDeliveryChangePending: the group waits for an answer (409 delivery-change-pending).
	ErrDeliveryChangePending = errors.New("delivery change pending")
	// ErrDeliveryChangeDayUnavailable: the day is not offered (422 delivery-change-day-unavailable).
	ErrDeliveryChangeDayUnavailable = errors.New("delivery change day unavailable")
)

// MaxHoldDays is the furthest a change moves a delivery (ADR 0023).
const MaxHoldDays = 7

// DeliveryChangeState is the state of a requested change. There is no expiry.
type DeliveryChangeState string

// The states of a delivery change.
const (
	DeliveryChangeStateRequested DeliveryChangeState = "REQUESTED"
	DeliveryChangeStateApplied   DeliveryChangeState = "APPLIED"
	DeliveryChangeStateRefused   DeliveryChangeState = "REFUSED"
)

// The reasons a group is not eligible.
const (
	IneligiblePickupOrder    = "PICKUP_ORDER"
	IneligibleConsolidated   = "CONSOLIDATED"
	IneligibleGroupState     = "GROUP_STATE"
	IneligibleNoAssignment   = "NO_ASSIGNMENT"
	IneligiblePackageState   = "PACKAGE_STATE"
	IneligibleSharedPackage  = "SHARED_PACKAGE"
	IneligiblePromiseAtRisk  = "PROMISE_AT_RISK"
	IneligibleNoLaterDay     = "NO_LATER_DAY"
	packageStateVoided       = "VOIDED"
	defaultRefusalReasonCode = "REFUSED"
)

var reasonCode = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// PackageFact is what the consumed events reported of one package of a group.
type PackageFact struct {
	TrackingNumber string
	State          string
}

// ChangeFacts are the facts about a group that live outside the aggregate.
type ChangeFacts struct {
	Packages []PackageFact
	// Shared: a package of the group also carries another group.
	Shared bool
	// AtRisk: delivery-promise reports the group's promise at risk.
	AtRisk bool
}

// DeliveryChangeEligibility applies the table of ADR 0023 to one group. It
// returns the tracking numbers known for the group and "" when eligible, else
// the reason code. The later days of delivery-promise are judged by the caller.
func (o *CustomerOrder) DeliveryChangeEligibility(groupNo int, f ChangeFacts) ([]string, string, error) {
	g, err := o.group(groupNo)
	if err != nil {
		return nil, "", err
	}
	if reason := o.excluded(*g); reason != "" {
		return nil, reason, nil
	}
	numbers, ok := changeablePackages(*g, f.Packages)
	if !ok {
		return nil, IneligiblePackageState, nil
	}
	if f.Shared {
		return nil, IneligibleSharedPackage, nil
	}
	if f.AtRisk {
		return nil, IneligiblePromiseAtRisk, nil
	}
	return numbers, "", nil
}

// excluded is why the order or the group itself rules a change out, "" if not.
func (o *CustomerOrder) excluded(g GroupPromise) string {
	if o.pickupPointID != "" {
		return IneligiblePickupOrder
	}
	if g.Tier == TierConsolidated {
		return IneligibleConsolidated
	}
	if g.Status != GroupLocked && g.Status != GroupShipped {
		return IneligibleGroupState
	}
	if g.AssignmentID == "" {
		return IneligibleNoAssignment
	}
	return ""
}

// changeablePackages reports whether no package of the group has reached the
// station, and the tracking numbers of the group. A SHIPPED group must have a
// state for every announced package; a LOCKED one may have none yet.
func changeablePackages(g GroupPromise, facts []PackageFact) ([]string, bool) {
	if len(g.DeliveredTrackingNumbers) > 0 {
		return nil, false
	}
	seen := map[string]bool{}
	numbers := []string{}
	for _, p := range facts {
		seen[p.TrackingNumber] = true
		switch p.State {
		case packageStateVoided:
			continue
		case "LABELLED", "HANDED_OVER", "IN_TRANSIT":
		case "":
			if g.Status == GroupShipped {
				return nil, false
			}
		default:
			return nil, false
		}
		numbers = append(numbers, p.TrackingNumber)
	}
	if g.Status == GroupShipped {
		unknown := slices.ContainsFunc(g.TrackingNumbers, func(tn string) bool { return !seen[tn] })
		if unknown || len(numbers) == 0 {
			return nil, false
		}
	}
	sort.Strings(numbers)
	return slices.Compact(numbers), true
}

// ChangeRecord is the stored DeliveryChange of one group.
type ChangeRecord struct {
	DeliveryChange
	State       DeliveryChangeState
	Reason      string // set on REFUSED only
	RequestedAt time.Time
	AnsweredAt  time.Time
}

// ChangeRequest is what a new delivery change asks for. TrackingNumbers come
// from DeliveryChangeEligibility.
type ChangeRequest struct {
	ChangeID        string
	GroupNo         int
	Kind            DeliveryChangeKind
	NotBeforeDate   string
	TrackingNumbers []string
}

// RequestDeliveryChange builds the REQUESTED change of an eligible group and
// its DeliveryChangeRequested event. The order itself does not change.
func (o *CustomerOrder) RequestDeliveryChange(in ChangeRequest, now time.Time) (ChangeRecord, []shared.Event, error) {
	g, err := o.group(in.GroupNo)
	if err != nil {
		return ChangeRecord{}, nil, err
	}
	if !shared.ValidID(in.ChangeID) || g.AssignmentID == "" {
		return ChangeRecord{}, nil, shared.Invalid("changeId and assignmentId are required")
	}
	if in.Kind != DeliveryChangeLaterDay && in.Kind != DeliveryChangeHold {
		return ChangeRecord{}, nil, shared.Invalid("kind must be LATER_DAY or HOLD")
	}
	if _, err := time.Parse(time.DateOnly, in.NotBeforeDate); err != nil {
		return ChangeRecord{}, nil, shared.Invalid("notBeforeDate must be a date")
	}
	at := shared.UTC(now)
	rec := ChangeRecord{
		DeliveryChange: DeliveryChange{
			OrderID: o.id, ChangeID: in.ChangeID, GroupNo: in.GroupNo, PromiseID: g.PromiseID, AssignmentID: g.AssignmentID,
			Kind: in.Kind, NotBeforeDate: in.NotBeforeDate, TrackingNumbers: append([]string{}, in.TrackingNumbers...),
		},
		State: DeliveryChangeStateRequested, RequestedAt: at,
	}
	return rec, []shared.Event{DeliveryChangeRequested{Header: shared.Header{Version: o.version, At: at}, DeliveryChange: rec.DeliveryChange}}, nil
}

// Apply records that the hold was accepted. An answered change is unchanged.
func (c *ChangeRecord) Apply(version int64, now time.Time) []shared.Event {
	if c.State != DeliveryChangeStateRequested {
		return nil
	}
	c.State, c.AnsweredAt = DeliveryChangeStateApplied, shared.UTC(now)
	return []shared.Event{DeliveryChangeApplied{Header: shared.Header{Version: version, At: c.AnsweredAt}, DeliveryChange: c.DeliveryChange}}
}

// Refuse records that the change will not happen. A reason that is not an
// UPPER_SNAKE code becomes REFUSED. An answered change is unchanged.
func (c *ChangeRecord) Refuse(reason string, version int64, now time.Time) []shared.Event {
	if c.State != DeliveryChangeStateRequested {
		return nil
	}
	if !reasonCode.MatchString(reason) {
		reason = defaultRefusalReasonCode
	}
	c.State, c.Reason, c.AnsweredAt = DeliveryChangeStateRefused, reason, shared.UTC(now)
	return []shared.Event{DeliveryChangeRefused{Header: shared.Header{Version: version, At: c.AnsweredAt}, DeliveryChange: c.DeliveryChange, Reason: reason}}
}

// NotEligible wraps ErrDeliveryChangeNotEligible with the reason code.
func NotEligible(groupNo int, reason string) error {
	return fmt.Errorf("%w: group %d: %s", ErrDeliveryChangeNotEligible, groupNo, reason)
}
