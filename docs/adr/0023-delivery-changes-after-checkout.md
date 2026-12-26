# ADR 0023: Delivery changes after checkout: a later day or a hold

## Status

Proposed (2026-12-26). Extends [ADR 0004](./0004-cloudevents-envelope-and-type-catalogue.md) (three published
types). Only the producer contract of those types exists; no route, state or publication does.

## Context

After checkout the shopper can only cancel. Read on each repository's `develop`:

- last-mile-delivery inducts a package in the transaction that records its arrival at the station and has no way to
  take it out of a wave. It places it into the earliest open wave, knowing no promise date.
- A label fixes the destination, the station and the stop, and is issued once per package. A redirect to a pickup
  point or a new address after that needs a relabel design that does not exist.
- delivery-promise has no route a caller can use to revise a promise, and a revised window never moves earlier.
- This service ignores `PromiseRevised.reason` and decides a `DELAY_EXPECTED` notice for every newer revision.

## Decision

1. **Scope.** A change moves one shipment group to a later day (`LATER_DAY`) or holds it some days (`HOLD`), at most
   7 days ahead. Both are a `notBeforeDate`, a station local date. No redirect, no new address.
2. **State.** A `DeliveryChange` per group: `REQUESTED`, `APPLIED`, `REFUSED`; one pending per group.
3. **Eligibility.**

   | Group | Eligible |
   | --- | --- |
   | `PROMISED` | no: there is no `assignmentId` to key the hold on |
   | `LOCKED`, or `SHIPPED` with every package `LABELLED`, `HANDED_OVER` or `IN_TRANSIT` | yes |
   | any package `AT_STATION` or later; `DELIVERED`, `LOST`, `RETURNED`; cancellation requested or done | no |
   | no `assignmentId` (shipped without a lock), pickup-point order, `CONSOLIDATED`, shared tracking number, promise at risk | no |
   | carrier-handoff area (delivery-promise offers no later day) | no |

4. **Choreography.** The only synchronous call is a read of the later days from delivery-promise.
   `DeliveryChangeRequested` is consumed by last-mile-delivery, which answers `DeliveryHoldAccepted` or
   `DeliveryHoldRefused`. This service then records and publishes `DeliveryChangeApplied` or
   `DeliveryChangeRefused`. delivery-promise moves the window on `Applied` only, because it cannot move it back.
5. **Events.** The three types on `retailnetwork.customer-ordering.events`, subject and key = `orderId`; `data` is
   `changeId, orderId, groupNo, promiseId, assignmentId, kind, notBeforeDate, trackingNumbers`, plus `reason` (an
   open UPPER_SNAKE set) on `Refused`. No address, shopper or money.
6. **Off by default.** `DELIVERY_CHANGE_POLICY` = `off` (default) or `later-day`, added with the routes. It stays
   `off` until last-mile-delivery, shipping-and-tracking and delivery-promise apply their part in production.
7. **No delay notice.** A `PromiseRevised` with reason `CUSTOMER_REQUESTED` updates the window and decides no
   `DELAY_EXPECTED`. This must ship before the policy is turned on.

## Consequences

- The answer is asynchronous. A package that arrives first is refused.
- `AT_STATION` here is what the consumed scans reported, so it can lag; last-mile-delivery has the final word.
- last-mile-delivery records the `assignmentId` of an arrival only when the label reached it first. Its refusal must
  therefore check the `trackingNumbers` as well as the assignment.
- A request nobody answers stays `REQUESTED` and blocks further changes of the group. The routes must not be turned
  on without the consumer; an expiry is left to the task that adds the state.
- `Applied` means the hold was accepted, not that the window already moved: the new window arrives later with
  `PromiseRevised`, and if delivery-promise cannot move it the old window stays shown.
- Not in this decision: unlocked groups, redirect, address change, undo, reserving wave capacity.
