# ADR 0024: The `DISRUPTION_DELAY` notice family and tolerant policy rows

## Status

Proposed (2026-12-26). Extends [ADR 0017](./0017-notification-policy-and-shopper-notice-decided.md).

## Context

delivery-promise can put a promise at risk with the reason `DISRUPTION` when a
declared disruption (weather, strike, closure) makes the path miss its window.
customer-ordering already shows that reason on the tracking view, but no notice
family lets an operator tell the shopper.

ADR 0017 requires a policy document to hold exactly one row per family, and the
same rule runs when a stored version is restored. Adding a family under that
rule would make every published version unreadable and refuse every existing
seven-row `PUT /notification-policy`.

## Decision

- New family `DISRUPTION_DELAY`, decided from the consumed `PromiseAtRisk` with
  reason `DISRUPTION`, in the same unit of work as the tracking-view patch, and
  published as the existing `ShopperNoticeDecided`. Default notifier `NOBODY`.
- One notice each time a group TURNS at risk by a disruption: a repeat while the
  group already shows `DISRUPTION`, or a stale risk fact (ADR 0021), decides
  nothing. A risk raised again after a clear is a new fact.
- `fact` is `{reason: "DISRUPTION", detectedAt}`; `detectedAt` (the event `time`
  when the producer omits it) enters the `noticeKey` digest. It is a new
  optional field of `ShopperNoticeFact`. No scope, note or shopper data.
- The `DISRUPTION_DELAY` row is optional. The seven ADR 0017 families stay
  required. An omitted row means `NOBODY`. `PUT` takes seven or eight rows. A
  document is stored with the rows it was published with; the built-in default
  (version 0) keeps its seven rows.
- In `GET` and `PUT` answers `rows` stays the seven ADR 0017 families. The
  eighth is answered in the new optional `optionalRows`, absent unless
  published. Widening `rows` would break response validators (the
  `spec-breaking` gate refuses a larger `maxItems`).

## Consequences

- No migration and no change to stored versions.
- A client that wants to wake the family up sends an eighth row.
- A client that republishes what it read must send `optionalRows` back inside
  `rows`, or the family falls back to `NOBODY`.
- Once an eight-row version is stored, a release without this ADR cannot read
  it. Before rolling back, publish a seven-row version with the new release: the
  old release reads only the highest version.
- Consumers of `ShopperNoticeDecided` see a new enum value and must ignore a
  family they do not know. No context in the network consumes the event today.
- The analytics read side counts the family by name.
