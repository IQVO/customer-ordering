# ADR 0020: Bounded retry and a checkout budget for delivery-promise; no fallback promise

## Status

Accepted (2026-12-13). Narrows hotspot H1 of the EventStorming board and the first assumption of the
bounded-context canvas. It changes no contract, no event and no order state; it builds on
[ADR 0002](./0002-aggregates-and-invariants.md) (A12, A13, A14) and
[ADR 0019](./0019-every-problem-type-has-a-replay-class.md).

## Context

If delivery-promise is slow or down, `POST /checkout` answers `503 delivery-promise-unavailable` and the
shopper has to retry. Two residual gaps made that worse than it needed to be:

1. **No retry, no overall deadline.** `promiseGroups` (`internal/application/usecases/checkout.go`) makes a
   promise per group and then confirms each one, every call a single attempt with its own
   `DELIVERY_PROMISE_TIMEOUT` (5 s). One dropped packet or one 503 during a rollout of delivery-promise failed
   the checkout, and a checkout of N groups on a slow delivery-promise could hold the request for about
   2N x 5 s (`http.Server` has only `ReadHeaderTimeout`) before the 503.
2. **A contract bug looks like an outage.** `mapRefusal` (`internal/adapters/outbound/deliverypromise/gateway.go`)
   mapped every status it did not know, a 400, 401 or 403 included, to `ports.ErrPromiseUnavailable`, so a
   request this service built wrongly was answered as "delivery-promise is down" and counted as such.

Alternatives weighed:

- **A fallback (provisional) promise computed here, so the order is accepted without delivery-promise.**
  Rejected. The ADR 0002 invariant "every group has a promise" (`customerorder.ErrLineWithoutPromise`) and the
  consumers of `PromiseRevised`, `PromiseAtRisk`, `PromiseKept` and `PromiseBroken`, which key on `promiseId`,
  would have nothing to hang on; capacity is held only by delivery-promise; and
  [ADR 0003](./0003-consumed-contracts-and-local-read-models.md) forbids a local read model of it. Placing the
  order after the confirm (G7) is what guarantees that a placed order has a held promise. **Accepting an order
  without a held promise is a business decision for the owner, not one taken here.** It stays open.
- **Retry at the use case.** Rejected: the gateway knows which answers say "try again" (transport error,
  429, 502, 503, 504) and the use case would have to learn HTTP.
- **Retry everything.** Rejected: a 4xx is a refusal or a bug and repeats; a 500 may be a defect that repeats
  and its call may have run.
- **A circuit breaker.** Not built. A per-pod breaker needs a state machine, a half-open probe policy and
  tuning against failure modes we have not measured; the retry cap and the budget below already bound the cost
  of one failing checkout. Revisit if `ordering.delivery_promise.budget_exhausted` shows sustained storms.

## Decision

1. **Bounded retry inside the gateway.** `quote`, `make` and `confirm` get at most `DELIVERY_PROMISE_RETRIES`
   extra attempts (default 2, so 3 attempts; 0 turns it off). Only a transport error, a timeout and an HTTP
   429, 502, 503 or 504 are retried, never another 4xx, a 500 or an undecodable body. The wait is jittered
   (about 200 ms, then 400 ms, +-25%); a `Retry-After` of the answer (seconds or an HTTP date) is honoured and
   capped at 2 s. Every attempt carries the SAME `Idempotency-Key` (`<orderId>:<groupNo>`,
   `<orderId>:<groupNo>:confirm`), so delivery-promise applies a make or a confirm once; a quote is pure.
   Retrying stops at once when the context is done or when the wait would outlive its deadline.
   `CancelPromise` is not retried here: the compensation worker already does.
2. **A checkout-wide budget.** `DELIVERY_PROMISE_BUDGET` (default 10 s) is a context deadline over every make
   and confirm of one checkout (`usecases/checkout_budget.go`, `Deps.PromiseBudget`). Boot fails, naming the
   variable, when it is not a positive Go duration or is not larger than `DELIVERY_PROMISE_TIMEOUT`, because a
   single call would then spend all of it. A spent budget is `ports.ErrPromiseUnavailable`: the answer stays
   `503 delivery-promise-unavailable` (replay class `RETRYABLE`, ADR 0019) and now carries `Retry-After: 5`.
   No call is sent after the deadline. A client that went away is not a spent budget.
3. **Compensation is unchanged.** A confirm whose outcome is still unknown after the retries or at the
   deadline cancels the already confirmed groups and its own group (A14); a failed cancel goes to the
   compensation queue. A shopper retry reuses the same promises (A13).
4. **A contract error is not an outage.** Any 4xx other than the typed refusals (404, 409, 422) is the new
   `ports.ErrPromiseContract`. It has no problem type: the REST adapter answers the opaque `500 internal-error`
   (never stored, ADR 0019) and logs the error, and the checkout metric counts it as `internal-error`. It is
   never retried.
5. **Metrics.** `ordering.delivery_promise.retries` (`operation`, `reason`) and
   `ordering.delivery_promise.budget_exhausted`, on the meter of `ordering.orders.placed`
   ([ADR 0007](./0007-fleet-observability-standard.md)).

## Consequences

- A blip of delivery-promise (a restart, a 503 of a rollout, one lost packet) no longer fails a checkout; the
  extra latency is bounded by the budget. The worst case of a checkout under an outage drops from about
  2N x 5 s to 10 s.
- The shopper still gets a 503 when delivery-promise stays down past the budget: there is still no fallback
  promise, by decision (see Context). The owner may decide otherwise in a later ADR.
- More load on a struggling delivery-promise: up to three attempts per call. The jitter, the cap of 2 retries
  and the budget bound it; `DELIVERY_PROMISE_RETRIES=0` switches it off.
- A deployment that sets `DELIVERY_PROMISE_TIMEOUT` to 10 s or more must also set a larger
  `DELIVERY_PROMISE_BUDGET`, or the service refuses to boot.
- No change to `apis/asyncapi.yaml`, the CloudEvents catalogue, `system/interactions.overlay.yaml` (the same
  four calls) or the order state. `apis/openapi.yaml` documents the optional `Retry-After` on the 503.
- Watch `ordering.delivery_promise.retries` (a rising rate means delivery-promise is flapping before it fails)
  and `budget_exhausted`.
