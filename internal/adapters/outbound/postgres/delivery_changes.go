package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/claudioed/customer-ordering/internal/adapters/outbound/postgres/pgtx"
	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

// DeliveryChangeRepository is the Postgres ports.DeliveryChangeRepository.
type DeliveryChangeRepository struct{ pool *pgxpool.Pool }

var _ ports.DeliveryChangeRepository = (*DeliveryChangeRepository)(nil)

// NewDeliveryChangeRepository constructs a DeliveryChangeRepository over pool.
func NewDeliveryChangeRepository(pool *pgxpool.Pool) *DeliveryChangeRepository {
	return &DeliveryChangeRepository{pool: pool}
}

const changeColumns = `change_id, order_id, group_no, promise_id, assignment_id, kind, to_char(not_before_date, 'YYYY-MM-DD'),
	tracking_numbers, state, reason, requested_at, answered_at`

func scanChange(row pgx.Row) (customerorder.ChangeRecord, error) {
	var (
		c        customerorder.ChangeRecord
		kind     string
		state    string
		answered *time.Time
	)
	err := row.Scan(&c.ChangeID, &c.OrderID, &c.GroupNo, &c.PromiseID, &c.AssignmentID, &kind, &c.NotBeforeDate,
		&c.TrackingNumbers, &state, &c.Reason, &c.RequestedAt, &answered)
	c.Kind, c.State = customerorder.DeliveryChangeKind(kind), customerorder.DeliveryChangeState(state)
	c.RequestedAt, c.AnsweredAt = c.RequestedAt.UTC(), timeOrZero(answered)
	return c, err
}

// Get implements ports.DeliveryChangeRepository.
func (r *DeliveryChangeRepository) Get(ctx context.Context, changeID string) (customerorder.ChangeRecord, error) {
	lock := ""
	if _, ok := pgtx.From(ctx); ok {
		lock = " FOR UPDATE"
	}
	c, err := scanChange(queryFor(ctx, r.pool).QueryRow(ctx, `SELECT `+changeColumns+` FROM delivery_changes WHERE change_id = $1`+lock, changeID))
	if errors.Is(err, pgx.ErrNoRows) {
		return customerorder.ChangeRecord{}, fmt.Errorf("delivery change %s: %w", changeID, ports.ErrNotFound)
	}
	if err != nil {
		return customerorder.ChangeRecord{}, fmt.Errorf("read delivery change %s: %w", changeID, err)
	}
	return c, nil
}

// ListByOrder implements ports.DeliveryChangeRepository.
func (r *DeliveryChangeRepository) ListByOrder(ctx context.Context, orderID customerorder.ID) ([]customerorder.ChangeRecord, error) {
	rows, err := queryFor(ctx, r.pool).Query(ctx,
		`SELECT `+changeColumns+` FROM delivery_changes WHERE order_id = $1 ORDER BY requested_at, change_id`, string(orderID))
	if err != nil {
		return nil, fmt.Errorf("read delivery changes of order %s: %w", orderID, err)
	}
	defer rows.Close()
	out := []customerorder.ChangeRecord{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return nil, fmt.Errorf("scan delivery change of order %s: %w", orderID, err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Save implements ports.DeliveryChangeRepository.
func (r *DeliveryChangeRepository) Save(ctx context.Context, c customerorder.ChangeRecord) error {
	_, err := queryFor(ctx, r.pool).Exec(ctx, `
		INSERT INTO delivery_changes (change_id, order_id, group_no, promise_id, assignment_id, kind, not_before_date,
			tracking_numbers, state, reason, requested_at, answered_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::date, $8, $9, $10, $11, $12)
		ON CONFLICT (change_id) DO UPDATE SET state = EXCLUDED.state, reason = EXCLUDED.reason, answered_at = EXCLUDED.answered_at`,
		c.ChangeID, string(c.OrderID), c.GroupNo, c.PromiseID, c.AssignmentID, string(c.Kind), c.NotBeforeDate,
		append([]string{}, c.TrackingNumbers...), string(c.State), c.Reason, c.RequestedAt.UTC(), nullTime(c.AnsweredAt))
	if _, dup := isUniqueViolation(err); dup {
		return fmt.Errorf("order %s group %d: %w", c.OrderID, c.GroupNo, customerorder.ErrDeliveryChangePending)
	}
	if err != nil {
		return fmt.Errorf("save delivery change %s: %w", c.ChangeID, err)
	}
	return nil
}
