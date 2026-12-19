# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzOrderIDArgs` | `internal/adapters/inbound/a2a` | FuzzOrderIDArgs: the {orderId} argument decoder never panics on any bytes. An accepted id is one the REST adapter would also accept (non-blank, no NUL, at most 64 bytes) and a refusal carries no id and names the status the problem |
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted document is one JSON value (trailing data, including a stray closing bracket, is never accepted), or empty (documented: an absent docume |
| `FuzzOrderIDGuard` | `internal/adapters/inbound/mcp` | FuzzOrderIDGuard: the orderId guard of the tool arguments never panics and accepts exactly the ids of 1 to 64 bytes (the REST adapter's guard), returning them unchanged; every other id is a tool error. |
| `FuzzDecodeJSONAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/http` | FuzzDecodeJSONAcceptsOnlyOneJSONValue: any request body either decodes or is rejected; an accepted body is exactly one JSON value (trailing data, including a stray closing bracket, is never accepted). |
| `FuzzContainsNULAgreesWithJSONStrings` | `internal/adapters/inbound/http` | FuzzContainsNULAgreesWithJSONStrings: containsNUL never panics on any bytes, and for a JSON string it agrees with the string itself (raw NUL byte or the \u0000 escape found; an escaped backslash followed by "u0000" is not a NUL). |
| `FuzzWriteEndpointsBody` | `internal/adapters/inbound/http` | FuzzWriteEndpointsBody: any body on any write endpoint, with a valid, a retried or a missing Idempotency-Key, never produces a 5xx and always a well-formed problem on a client error. |
| `FuzzReadEndpointsPathAndQuery` | `internal/adapters/inbound/http` | FuzzReadEndpointsPathAndQuery: any path segment or query string on the read endpoints never produces a 5xx (an unknown order, a bad cursor or an unknown query parameter is a client error). |
| `FuzzDecodeCursor` | `internal/adapters/inbound/http/page` | FuzzDecodeCursor: any string is either rejected with ErrInvalidCursor or decodes to a position with a non-empty id that re-encodes to a cursor decoding to the same position. |
| `FuzzLimitAndCursorQuery` | `internal/adapters/inbound/http/page` | FuzzLimitAndCursorQuery: any raw query string never panics the query readers, and Limit only ever returns a value inside 1..MaxLimit. |
| `FuzzAnalyticsConsumerEventData` | `internal/adapters/inbound/kafka` | FuzzAnalyticsConsumerEventData: a well-formed CloudEvent around ANY data, of each projected type: HandleMessage never panics and, with a projection and a dead-letter writer that never fail, always returns nil (every deterministic  |
| `FuzzAnalyticsConsumerRawMessage` | `internal/adapters/inbound/kafka` | FuzzAnalyticsConsumerRawMessage: any bytes never panic the projector's consumer and are skipped (nil). |
| `FuzzConsumersEventData` | `internal/adapters/inbound/kafka` | FuzzConsumersEventData drives the real use cases (in-memory store, one placed order) with a well-formed CloudEvent around ANY data payload, of every consumed type: it never panics, and the outcome is nil (handled or skipped) or cl |
| `FuzzConsumersRawMessage` | `internal/adapters/inbound/kafka` | FuzzConsumersRawMessage: any bytes on the topic never panic a consumer; bytes that are not a CloudEvent of a handled type are skipped (nil), a handled type with a broken payload is poison (a bare envelope of a handled type is one: |
| `FuzzRegisterEmail` | `internal/domain/shopper` | FuzzRegisterEmail: Register never panics; an accepted e-mail is stored normalised, normalising it again is a no-op, and the shopper restores from its own snapshot. |
| `FuzzValidConsolidationKey` | `internal/domain/customerorder` | FuzzValidConsolidationKey: an accepted key is empty or exactly 64 lower-case hex characters, so it is also safe as the hex form of a digest and never carries upper case or separators. |
| `FuzzCheckChoice` | `internal/domain/customerorder` | FuzzCheckChoice: the chosen delivery day belongs to a CONSOLIDATED group only, and an accepted day is a real calendar date written exactly YYYY-MM-DD (it parses and formats back to itself). |
| `FuzzValidID` | `internal/domain/shared` | FuzzValidID: an accepted id is 1 to MaxID ASCII characters, starts with a letter or digit and holds only the documented punctuation; a valid time zone name is a valid free text too. |
| `FuzzValidTextN` | `internal/domain/shared` | FuzzValidTextN: accepted text is trimmed, non-empty, control-free and within the limit. |
| `FuzzShipToValidate` | `internal/domain/shipto` | FuzzShipToValidate: Validate never panics on any field text, and what it accepts has the derived values every consumer relies on (a 3 character prefix of the normalised code). |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestCursorRoundTripProp` | `internal/adapters/inbound/http/page` | TestCursorRoundTripProp: Decode(Encode(p)) == p for every position with a non-empty id. |
| `TestPagesConcatenateToTheFullListProp` | `internal/adapters/inbound/http/page` | TestPagesConcatenateToTheFullListProp: walking a keyset-ordered collection page by page returns every row once, in order, never more than `limit` per page, and ends on a page without a cursor. |
| `TestLimitProp` | `internal/adapters/inbound/http/page` | TestLimitProp: Limit accepts exactly the integers 1..MaxLimit and rejects everything else. |
| `TestShopperSavedAddressesProp` | `internal/domain/shopper` | TestShopperSavedAddressesProp is the model test of the Shopper aggregate. |
| `TestCustomerOrderCommandsProp` | `internal/domain/customerorder` | TestCustomerOrderCommandsProp: random commands against a placed order never break the group state graph, never mutate on refusal, bump the version by one, keep the persisted form restorable, and are idempotent when repeated. |
| `TestDeriveIsOrderIndependentProp` | `internal/domain/customerorder` | TestDeriveIsOrderIndependentProp: the order status is a function of the multiset of group states that matches the status table, and an order is CANCELLED exactly when every group is. |
| `TestPlaceRestoreRoundTripProp` | `internal/domain/customerorder` | TestPlaceRestoreRoundTripProp: any valid order places, every line lands in exactly one group, CustomerOrderPlaced lists the same lines, and the snapshot restores to an identical order. Taking a line out of its group is refused wit |
| `TestUTCProp` | `internal/domain/shared` | TestUTCProp: UTC is idempotent, lands in UTC, never moves an instant by a microsecond or more and keeps the zero time zero. |
| `TestPublishRestoreProp` | `internal/domain/notice` | TestPublishRestoreProp: a published policy is the next version, answers each family with the notifier of its row whatever the order of the rows, and restores from its snapshot (rows in catalogue order). A document missing a family |
| `TestNoticeKeyProp` | `internal/domain/notice` | TestNoticeKeyProp: the key is a pure function of (order, group, family, fact) and tells two different occurrences apart: a re-assigned window is a new fact, a replay is the same key. |
| `TestNormalizeProp` | `internal/domain/shipto` | TestNormalizeProp: Normalize is idempotent, case-insensitive on ASCII and keeps only A-Z and 0-9. |
| `TestShipToDerivedValuesProp` | `internal/domain/shipto` | TestShipToDerivedValuesProp: for a valid address the destination prefix is 3 normalised characters that PrefixMatches accepts, any other prefix of the code matches too, and the consolidation address ignores the recipient name and  |

## Not covered, and why

- The Kafka consumers run over the in-memory store with never-failing fakes; transient-failure and rollback behaviour stays with the example tests (`flakyOrders`, `countingUoW`) and the integration tests.
- The use cases (`internal/application`) are exercised through the REST fuzz and the consumer fuzz, not on their own; the keyer of the consolidation key (HMAC) and the report projection SQL are covered by example and integration tests only.
- Projector replay and database-backed behaviour: integration tests (testcontainers) cover them.

## Findings

- `decodeJSON` and the A2A `decodeStrict` accepted a body with a stray closing bracket (`{}}`): `dec.More()` is false before `}`/`]`. Fixed in its own commit; seeds in the `FuzzDecode*` targets.

## Observations (behaviour kept; not changed by this PR)

- **Consumers: a domain validation error is retried.** A payload that passes the adapter's required-field checks but that the domain refuses (a `FulfillmentLocked` without `nodeId`, an assignment id with characters outside the id alphabet, a padded tracking number in `FulfillmentShipped`) returns a plain `shared.ErrValidation` from the use case. `HandleMessage` documents "non-nil only for a transient failure", but this is neither `errBadPayload` nor skippable, so the run loop retries it with capped backoff for `domainMaxHandlerAttempts` and then dead-letters it. Bounded, and the end state (the DLQ) is the same as for poison, but the partition is held for the retry window. Found by `FuzzConsumersEventData` (seed `af598c93b5555d1a`); the oracle `fuzzOutcomeOK` allows exactly `nil`, poison and `shared.ErrValidation`. Classifying the validation errors as poison is a behaviour decision for the owner.
- **Consumers: a bare envelope of a handled type is poison, not skipped.** `{"specversion":"1.0","id":"0","source":"0","type":"…FulfillmentLocked"}` has no `data`, so it is dead-lettered at once. This is the documented rule (a handled type with a payload that can never be applied); the raw-bytes target allows it (seed `59b8100d405377ec`).
- **REST: an unrouted path answers chi's plain text, not a problem document.** `GET /orders/` (empty `{orderId}`) answers `404 page not found` as `text/plain`, while every routed error is `application/problem+json`. Found by `FuzzReadEndpointsPathAndQuery` (seed `7aa4809ba8d590a1`); the oracle accepts chi's default answer for an unrouted path only.
- **Domain: `CancelOrder` and `CancelUnkeepableGroup` do not validate `now`.** Every other command refuses the zero time; these two take the caller's clock, and with a zero `now` they produce an aggregate whose snapshot `Restore` refuses (`cancelRequestedAt`/`cancelledAt` zero). Unreachable today: both callers pass `Consumer.now()`/`CancelOrder.now()` from the clock port. `TestCustomerOrderCommandsProp` therefore draws a non-zero instant for these two commands.
- **Domain: a repeated lock on a group with a cancellation requested bumps the version.** `MarkInFulfillment` on a `CANCELLATION_REQUESTED` group records the assignment but leaves the state (A3); replaying it changes nothing but increments `version` each time. Replays of a consumed event are absorbed by the inbox claim, so only a direct repeat would show it. The idempotency check of the model test allows exactly this one version bump.

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.
