# ADR 0021: A cleared promise risk clears the at-risk signal; the newest risk fact wins

## Status

Accepted (2026-12-13). Extends [ADR 0003](./0003-consumed-contracts-and-local-read-models.md) (consumed
contracts and the tracking read model). No published event changes.

## Context

`PromiseAtRisk` sets the group's `atRiskReason` on the `group_signals` row, and nothing ever removed it.
delivery-promise now raises `com.retailnetwork.commerce.delivery-promise.promise.PromiseRiskCleared`
(`promiseId`, `orderId`, `groupNo`, `clearedReason`, `clearedAt`; subject and key = the promiseId) when a
promise flagged `PREDICTED_LATE` is on time again and back to CONFIRMED (delivery-promise ADR 0034). It also
raises `PromiseAtRisk` with the new reason `HOLD_LAPSED` (delivery-promise ADR 0033).

Both events share the key, so they normally arrive in order. A redelivery or a replay can still put an older
clear after a newer risk. The producer carries no per-promise risk version; each fact carries its own time
(`PromiseAtRisk.detectedAt`, `PromiseRiskCleared.clearedAt`).

## Decision

- `PromiseRiskCleared` clears the `atRiskReason` of the group holding the promise. REST
  (`GET /orders/{id}/tracking`), the MCP and A2A reads then show no risk.
- Migration 0013 adds `group_signals.at_risk_at`: the time of the latest risk fact applied, raised or cleared.
  A risk fact whose time is BEFORE it changes nothing (logged `stale risk fact ignored`). Equal times apply
  (a clear at the instant of the risk clears it). So an older clear never removes a newer risk, and a risk
  detected before the latest clear does not come back.
- The fact time is the payload's `detectedAt` / `clearedAt`, else the CloudEvents `time`, else now.
- `reason` stays free text: `HOLD_LAPSED`, and any value delivery-promise adds later, is shown as sent.
  `clearedReason` is not matched against the stored reason; the times decide.
- Tolerant decoding: unknown fields are ignored. A payload without `promiseId` or `orderId`, or one that is
  not valid JSON for the schema (a `clearedAt` that is not a date-time), is dead-lettered at once. An unknown
  order or promise is logged and skipped (ADR 0002 A7).

## Consequences

- One new column, nullable; rows written before it have no risk time, so the first fact after the upgrade
  always applies.
- The rule compares producer clocks of one context (delivery-promise), not this service's clock.
