package memory

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

var _ ports.DeliveryChangeRepository = (*DeliveryChangeRepository)(nil)

// DeliveryChangeRepository is the in-memory ports.DeliveryChangeRepository.
type DeliveryChangeRepository struct{ s *Store }

// Changes returns the DeliveryChangeRepository double.
func (s *Store) Changes() *DeliveryChangeRepository { return &DeliveryChangeRepository{s} }

func cloneChange(c customerorder.ChangeRecord) customerorder.ChangeRecord {
	c.TrackingNumbers = append([]string{}, c.TrackingNumbers...)
	return c
}

// Get implements ports.DeliveryChangeRepository.
func (r *DeliveryChangeRepository) Get(ctx context.Context, changeID string) (customerorder.ChangeRecord, error) {
	defer r.s.enter(ctx)()
	c, ok := r.s.changes[changeID]
	if !ok {
		return customerorder.ChangeRecord{}, fmt.Errorf("delivery change %s: %w", changeID, ports.ErrNotFound)
	}
	return cloneChange(c), nil
}

// ListByOrder implements ports.DeliveryChangeRepository.
func (r *DeliveryChangeRepository) ListByOrder(ctx context.Context, orderID customerorder.ID) ([]customerorder.ChangeRecord, error) {
	defer r.s.enter(ctx)()
	out := []customerorder.ChangeRecord{}
	for _, c := range r.s.changes {
		if c.OrderID == orderID {
			out = append(out, cloneChange(c))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].RequestedAt.Equal(out[j].RequestedAt) {
			return out[i].RequestedAt.Before(out[j].RequestedAt)
		}
		return out[i].ChangeID < out[j].ChangeID
	})
	return slices.Clip(out), nil
}

// Save implements ports.DeliveryChangeRepository.
func (r *DeliveryChangeRepository) Save(ctx context.Context, c customerorder.ChangeRecord) error {
	defer r.s.enter(ctx)()
	for id, other := range r.s.changes {
		if id != c.ChangeID && other.OrderID == c.OrderID && other.GroupNo == c.GroupNo &&
			other.State == customerorder.DeliveryChangeStateRequested && c.State == customerorder.DeliveryChangeStateRequested {
			return fmt.Errorf("order %s group %d: %w", c.OrderID, c.GroupNo, customerorder.ErrDeliveryChangePending)
		}
	}
	r.s.changes[c.ChangeID] = cloneChange(c)
	return nil
}
