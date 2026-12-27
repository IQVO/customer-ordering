package memory_test

import (
	"testing"
	"time"

	"github.com/claudioed/customer-ordering/internal/adapters/outbound/memory"
	"github.com/claudioed/customer-ordering/internal/adapters/outbound/repocontract"
)

func TestMemoryDoublesHonourTheRepositoryContract(t *testing.T) {
	repocontract.Run(t, func(t *testing.T) repocontract.Env {
		s := memory.NewStore(memory.NewClock(t0))
		return repocontract.Env{
			Orders: s.Orders(), Shoppers: s.Shoppers(), Tracking: s.Tracking(), Policies: s.Policies(), Inbox: s.Inbox(), Outbox: s.Outbox(), Changes: s.Changes(),
			UoW: s.UnitOfWork(), Idempotency: s.Idempotency(), Clock: memory.NewClock(t0),
			OutboxCount:       func(*testing.T) int { return len(s.Outbox().Events()) },
			Compensations:     s.Compensations(),
			CompensationCount: func(*testing.T) int { return len(s.Compensations().Enqueued()) },
		}
	})
}

// t0 is an arbitrary FIXED instant: the store judges TTL on the injected
// clock, never on the wall, so this date never goes stale.
var t0 = time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)
