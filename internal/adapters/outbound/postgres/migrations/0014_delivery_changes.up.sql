-- Delivery changes after checkout (ADR 0023): ids, a date and codes only.
CREATE TABLE delivery_changes (
    change_id        text PRIMARY KEY,
    order_id         text NOT NULL REFERENCES customer_orders (order_id) ON DELETE CASCADE,
    group_no         integer NOT NULL,
    promise_id       text NOT NULL,
    assignment_id    text NOT NULL,
    kind             text NOT NULL CHECK (kind IN ('LATER_DAY', 'HOLD')),
    not_before_date  date NOT NULL,
    tracking_numbers text[] NOT NULL DEFAULT '{}',
    state            text NOT NULL CHECK (state IN ('REQUESTED', 'APPLIED', 'REFUSED')),
    reason           text NOT NULL DEFAULT '',
    requested_at     timestamptz NOT NULL,
    answered_at      timestamptz
);

CREATE INDEX delivery_changes_order_idx ON delivery_changes (order_id);
CREATE UNIQUE INDEX delivery_changes_one_pending_idx ON delivery_changes (order_id, group_no) WHERE state = 'REQUESTED';
