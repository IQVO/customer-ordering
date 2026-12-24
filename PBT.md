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
| `TestCustomerOrderCommandsProp` | `internal/domain/customerorder` | TestCustomerOrderCommandsProp: random commands against a placed order never break the group state graph, never mutate on refusal, bump the version by one, keep the persisted form restorable, and are idempotent when repeated. |
| `TestDeriveIsOrderIndependentProp` | `internal/domain/customerorder` | TestDeriveIsOrderIndependentProp: the order status is a function of the multiset of group states that matches the status table, and an order is CANCELLED exactly when every group is. |
| `TestPlaceRestoreRoundTripProp` | `internal/domain/customerorder` | TestPlaceRestoreRoundTripProp: any valid order places, every line lands in exactly one group, CustomerOrderPlaced lists the same lines, and the snapshot restores to an identical order. Taking a line out of its group is refused wit |
| `TestUTCProp` | `internal/domain/shared` | TestUTCProp: UTC is idempotent, lands in UTC, never moves an instant by a microsecond or more and keeps the zero time zero. |
| `TestPublishRestoreProp` | `internal/domain/notice` | TestPublishRestoreProp: a published policy is the next version, answers each family with the notifier of its row whatever the order of the rows, and restores from its snapshot (rows in catalogue order). A document missing a family |
| `TestNoticeKeyProp` | `internal/domain/notice` | TestNoticeKeyProp: the key is a pure function of (order, group, family, fact) and tells two different occurrences apart: a re-assigned window is a new fact, a replay is the same key. |
| `TestNormalizeProp` | `internal/domain/shipto` | TestNormalizeProp: Normalize is idempotent, case-insensitive on ASCII and keeps only A-Z and 0-9. |
| `TestShipToDerivedValuesProp` | `internal/domain/shipto` | TestShipToDerivedValuesProp: for a valid address the destination prefix is 3 normalised characters that PrefixMatches accepts, any other prefix of the code matches too, and the consolidation address ignores the recipient name and  |
| `TestCustomerOrderModelProp` / `...PropCoverage` | `internal/domain/customerorder` | Model-based test of the CustomerOrder aggregate: an independent per-group model predicts every command's outcome (accepted, documented no-op, or the documented error via `errors.Is`) for legal and illegal arguments; after every step every group, the derived status, the version, cancelledAt and the identity equal the model, CustomerOrderCancelled carries exactly the moved groups, and `Restore(Snapshot())` round trips. The twin asserts every action, every group state, every order status and 54 outcomes were reached. |
| `TestShopperModelProp` / `...PropCoverage` | `internal/domain/shopper` | Model-based test of the Shopper aggregate (replaces the wave-1 `TestShopperSavedAddressesProp`): saved-address ids and addresses, the replay rule, the cap of 20, invalid ids and addresses, lookups, and Restore refusing a duplicated id or a 21st address. |
| `TestNotificationPolicyModelProp` / `...PropCoverage` | `internal/domain/notice` | Model-based test of the NotificationPolicy publication chain: each publish is the next version or one broken rule (missing / repeated / unknown family, unknown notifier, extra row, zero instant, current version out of range, the ceiling), a refusal leaves the chain unchanged, every family reads back, Restore round trips (version 0 is refused). |
| `TestOrderServiceModelProp` / `...PropCoverage` | `internal/application/usecases` | Application-layer model test over the in-memory adapters: checkout (Idempotency-Key-derived order id: a replay returns the stored order and publishes nothing, another shopper's key is a concurrent update), cancellation, the lock / ship / cancel-confirmed / cancel-refused / promise-unkeepable consumers, a redelivered CloudEvent id, and a policy publish; stored orders and the published CloudEvents (type, subject, groups, groupNos, reason, family, notifier, policyVersion, decoded from the real Kafka encoder) equal the model after every step. |
| `TestParseRangeProp` | `internal/analytics/report` | ParseRange equals a day-number oracle for omitted, valid and malformed bounds and any clock reading in any zone; every refusal is a parameter error. |
| `TestBoundKindsProp` | `internal/analytics/report` | BoundKinds equals a linear-scan oracle (most frequent first, ties by kind), never modifies its input, never returns nil. |
| `TestBuildProp` | `internal/analytics/report` | Build equals a per-day oracle (sparse days in order, exact totals, at most five kinds plus the remainder, no share without placed orders) and does not depend on the order of the reader rows. |
| `TestShareAndFreshnessProp` | `internal/analytics/report` | Share is absent exactly when the denominator is not positive and multiplies back; the freshness lag is never negative and asOf is UTC at the same instant. |
| `TestNormalizeFamilyProp` | `internal/analytics/report` | A known family is kept, anything else is UNRECOGNISED, normalising twice changes nothing. |
| `TestProjectionReplayProp` | `internal/adapters/outbound/analyticsstore` | Replay properties of the analytical projection (memory twin of the contract): the stream gives the model; a redelivered id reports applied=false and changes nothing; a re-published fact under a new id counts once; delivery order does not matter. |

## Not covered, and why

- The Kafka consumers run over the in-memory store with never-failing fakes; transient-failure and rollback behaviour stays with the example tests (`flakyOrders`, `countingUoW`) and the integration tests.
- The use cases (`internal/application`) are model-tested by `TestOrderServiceModelProp` for the order lifecycle; the delivery-tracking consumers (labels, scans, deliveries, losses, ETA, pickup, point flags), the revision / risk / kept / broken promise consumers and the HTTP Idempotency-Key middleware stay with the example tests, the REST fuzz and the consumer fuzz. The keyer of the consolidation key (HMAC) and the report projection SQL are covered by example and integration tests only.
- Projector replay and database-backed behaviour: integration tests (testcontainers) cover them.

## Findings

- `FuzzAnalyticsConsumerEventData` (nightly crasher `545d090156b8db54`): the oracle compared the projected order id with the RAW fuzz subject, but `json.Marshal` writes invalid UTF-8 as U+FFFD, so the subject on the wire (and the decoded `orderId`) is `"\ufffd-1"`, not `"\x89-1"`. The consumer was right; the oracle now compares with the subject as it is on the wire. Test-only fix in its own commit, seed committed.
- Wave-1 audit: `TestCustomerOrderCommandsProp` had no model (it checked the state graph, refusal-changes-nothing and idempotency, but never predicted an outcome, an error class or a field), and `TestShopperSavedAddressesProp` had no illegal ids, no coverage assertion and rarely reached the cap. Both are now covered by the model tests above (`TestCustomerOrderCommandsProp` is kept as a second, model-free oracle).
- `decodeJSON` and the A2A `decodeStrict` accepted a body with a stray closing bracket (`{}}`): `dec.More()` is false before `}`/`]`. Fixed in its own commit; seeds in the `FuzzDecode*` targets.

## Observations (behaviour kept; not changed by this PR)

- **Analytics: a notice decided in year 0 is projected.** A `ShopperNoticeDecided` without a CloudEvents `time` takes its freshness basis from `decidedAt` (the documented legacy branch), and `report.Event.Validate` only refuses the zero `time.Time` (year 1), so `decidedAt: "0000-01-01T00:00:00Z"` is projected and the report's freshness reads year 0. Seen in the input of the nightly crasher `545d090156b8db54`; harmless today (every publisher stamps the time, ADR 0018), a lower bound on the instant is a decision for the owner.
- **Domain: a refusal recorded on a group whose cancellation is requested.** `RefuseGroupCancellation` treats "same reason again" as a no-op only off CANCELLATION_REQUESTED; on CANCELLATION_REQUESTED it always moves to LOCKED. A group can only reach CANCELLATION_REQUESTED from PROMISED (never after a refusal), so it never holds a refusal reason there and the `g.Status != GroupCancellationRequested` half of the guard is unobservable today (a hand mutation dropping it is equivalent in every reachable state).
- **Consumers: a domain validation error was retried (fixed in the decisions PR, branch `fix/customer-ordering-validation-poison`).** A payload that passes the adapter's required-field checks but that the domain refuses (a `FulfillmentLocked` without `nodeId`, an assignment id with characters outside the id alphabet, a padded tracking number in `FulfillmentShipped`) returned a plain `shared.ErrValidation`; the run loop retried it with capped backoff for `domainMaxHandlerAttempts` before dead-lettering it, holding the partition. `HandleMessage` now classifies `shared.ErrValidation` like `errBadPayload`: poison (dead-lettered at once) with a DLQ and `DeadLetterInvalid`, otherwise skipped and logged. Found by `FuzzConsumersEventData` (seed `af598c93b5555d1a`); the oracle `fuzzOutcomeOK` now allows exactly `nil` and poison, and `TestRun_AValidationErrorIsPoisonAndIsNotRetried` pins one handling attempt.
- **Consumers: a bare envelope of a handled type is poison, not skipped.** `{"specversion":"1.0","id":"0","source":"0","type":"…FulfillmentLocked"}` has no `data`, so it is dead-lettered at once. This is the documented rule (a handled type with a payload that can never be applied); the raw-bytes target allows it (seed `59b8100d405377ec`).
- **REST: an unrouted path answers chi's plain text, not a problem document.** `GET /orders/` (empty `{orderId}`) answers `404 page not found` as `text/plain`, while every routed error is `application/problem+json`. Found by `FuzzReadEndpointsPathAndQuery` (seed `7aa4809ba8d590a1`); the oracle accepts chi's default answer for an unrouted path only.
- **Domain: `CancelOrder` and `CancelUnkeepableGroup` do not validate `now`.** Every other command refuses the zero time; these two take the caller's clock, and with a zero `now` they produce an aggregate whose snapshot `Restore` refuses (`cancelRequestedAt`/`cancelledAt` zero). Unreachable today: both callers pass `Consumer.now()`/`CancelOrder.now()` from the clock port. `TestCustomerOrderCommandsProp` therefore draws a non-zero instant for these two commands.
- **Domain: a repeated lock on a group with a cancellation requested bumps the version.** `MarkInFulfillment` on a `CANCELLATION_REQUESTED` group records the assignment but leaves the state (A3); replaying it changes nothing but increments `version` each time. Replays of a consumed event are absorbed by the inbox claim, so only a direct repeat would show it. The idempotency check of the model test allows exactly this one version bump.

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.

## Model-based coverage

Every package under `internal/domain/*`, the analytics rules and the main use-case service, by the
fleet standard's classes (A stateful aggregate -> model-based test; B pure policy / value object ->
stateless properties; C read model -> replay properties; D untrusted decoder -> fuzz; E nothing to test).

| Package | Class | Test | Notes |
|---|---|---|---|
| `internal/domain/customerorder` | A | `TestCustomerOrderModelProp` + `...PropCoverage` (new); wave-1 `TestCustomerOrderCommandsProp`, `TestDeriveIsOrderIndependentProp`, `TestPlaceRestoreRoundTripProp`, `FuzzValidConsolidationKey`, `FuzzCheckChoice` kept | 11 commands + observe + repeat, illegal commands asserted with `errors.Is`, Restore round trip in the invariant. Explicit 5-80 step loop with a weighted `advance` (see below). |
| `internal/domain/shopper` | A | `TestShopperModelProp` + `...PropCoverage` (new, replaces wave-1 `TestShopperSavedAddressesProp`); `FuzzRegisterEmail` kept | Explicit 5-80 step loop: reaching the 20-address cap needs ~20 accepted adds in one run. |
| `internal/domain/notice` | A | `TestNotificationPolicyModelProp` + `...PropCoverage` (new); `TestPublishRestoreProp`, `TestNoticeKeyProp` kept | The aggregate is a versioned document whose only command is `Publish(current, ...)`: the model is the publication CHAIN as the use case runs it. |
| `internal/domain/shipto` | B | wave 1: `TestNormalizeProp`, `TestShipToDerivedValuesProp`, `FuzzShipToValidate` | Value object; already covered (idempotence, derived values, never-panic oracle). |
| `internal/domain/shared` | B | wave 1: `TestUTCProp`, `FuzzValidID`, `FuzzValidTextN` | Id / text / zone checks and UTC; already covered. |
| `internal/analytics/report` | B | `TestParseRangeProp`, `TestBoundKindsProp`, `TestBuildProp`, `TestShareAndFreshnessProp`, `TestNormalizeFamilyProp` (new) | Pure KPI rules (ADR 0018): reference oracles + order independence. |
| `internal/adapters/outbound/analyticsstore` (projection) | C | `TestProjectionReplayProp` (new) | Replay / duplicate id / order independence over the memory twin; the Postgres SQL stays with the shared contract in the integration tests. |
| `internal/adapters/inbound/{http,mcp,a2a,kafka}`, `http/page` | D | wave 1 fuzz targets (table above) | Unchanged. |
| `internal/application/usecases` (order service) | A (service) | `TestOrderServiceModelProp` + `...PropCoverage` (new) | Idempotency key replay, inbox redelivery, CloudEvents type/subject/count/payload against the model. |

Why explicit loops instead of `t.Repeat`: the deep states (a group LOST or RETURNED, DELIVERED the
moment it ships, a whole order LOST/RETURNED, a shopper at the cap) need three to twenty specific
commands in a row; uniform `t.Repeat` draws over 11+ commands reached them in too few of rapid's
default 100 runs, and the coverage twins run at that default under `go test` and gremlins. The
weighted `advance` action runs the REAL next legal command through the same checked command methods,
and `repeat` re-sends the previous command with the same arguments (idempotency). The coverage twins
of the order and the service models pool three `rapid.Check` runs into one counter. Each coverage
twin ran 200-400 times with zero misses (`go test -run Coverage -count=200`).

Hand mutations (`go test -overlay`, the worktree never touched): each new property failed and shrank
on its mutant: a lock overriding a requested cancellation, an empty revised time zone clearing the
zone, a delivered package declared lost (customerorder); the cap checked before the replay rule
(shopper); a repeated family accepted (notice); BoundKinds tie-break inverted and a 31-day default range
(report); a replayed id applied again (analyticsstore); another shopper's checkout key replayed and
notices carrying policy version 0 (usecases).
