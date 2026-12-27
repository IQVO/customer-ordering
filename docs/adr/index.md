---
id: index
title: Architecture decision records
sidebar_label: ADR index
slug: /
sidebar_position: 0
---

# Architecture decision records

The decisions of `customer-ordering`, in the order they were taken. The ADR bodies
are immutable; a changed decision gets a new ADR that supersedes the old one.
The *Status* column is copied from each ADR's own `## Status` section.

| ADR | Title | Status |
| --- | --- | --- |
| [0001](./0001-customer-ordering-bounded-context.md) | Customer Ordering is a bounded context of the retail network | Accepted (bootstrap) |
| [0002](./0002-aggregates-and-invariants.md) | the CustomerOrder and Shopper aggregates, their invariants and the assumptions the model left open | Accepted (2026-10-23) |
| [0003](./0003-consumed-contracts-and-local-read-models.md) | consumed contracts, local read models and relationships | Accepted (2026-10-23) |
| [0004](./0004-cloudevents-envelope-and-type-catalogue.md) | CloudEvents envelope and type catalogue | Accepted (2026-10-23) |
| [0005](./0005-mcp-server-adoption.md) | a read-only MCP server | Accepted (2026-10-24) |
| [0006](./0006-console-remote.md) | the console remote (customer_ordering_mfe) — a read-only screen over the existing REST | Accepted (2026-10-24) |
| [0007](./0007-fleet-observability-standard.md) | Adopt the fleet observability standard (logs, metrics, traces) | Accepted (2026-10-25) |
| [0008](./0008-a2a-inbound-adapter.md) | A2A inbound adapter: a read-only Agent2Agent agent | Accepted (2026-10-30) |
| [0009](./0009-delivery-window-time-zone.md) | the delivery window carries its local time zone | Accepted (2026-10-30) |
| [0010](./0010-adopt-the-fleet-rest-api-guideline.md) | Adopt the fleet REST API guideline | Accepted (2026-11-01) |
| [0011](./0011-agent-authority-levels-and-complete-mcp-surface.md) | agent authority levels and complete MCP surface | Accepted (2026-11-02) |
| [0012](./0012-consolidation-key-and-shared-tracking-numbers.md) | the consolidation key and shared tracking numbers | Accepted (2026-11-10) |
| [0013](./0013-consolidated-tier-and-chosen-delivery-day.md) | the CONSOLIDATED tier and the stored chosen delivery day | Accepted (2026-11-10) |
| [0014](./0014-day-of-eta-window-on-the-tracking-view.md) | the day-of ETA window on the tracking view | Accepted (2026-11-11) |
| [0015](./0015-delivery-point-advisory-on-the-tracking-view.md) | the delivery-point advisory on the tracking view | Accepted (2026-11-11) |
| [0016](./0016-checkout-to-a-pickup-point.md) | checkout to a pickup point | Accepted (2026-11-13) |
| [0017](./0017-notification-policy-and-shopper-notice-decided.md) | the notification policy and `ShopperNoticeDecided` | Accepted (2026-11-14) |
| [0018](./0018-analytics-read-side.md) | analytics read side | Accepted (2026-11-17) |
| [0019](./0019-every-problem-type-has-a-replay-class.md) | every problem type has a replay class; a retryable refusal is not stored | Accepted (2026-11-18) |
| [0020](./0020-bounded-retry-and-a-checkout-budget-for-delivery-promise.md) | bounded retry and a checkout budget for delivery-promise; no fallback promise | Accepted (2026-12-13) |
| [0021](./0021-a-cleared-promise-risk-clears-the-at-risk-signal.md) | a cleared promise risk clears the at-risk signal; the newest risk fact wins | Accepted (2026-12-13) |
| [0022](./0022-fleet-observability-standard-v2.md) | fleet observability standard v2: client, database, producer and MCP spans; payload-free decode errors | Accepted (2026-12-25) |
| [0023](./0023-delivery-changes-after-checkout.md) | delivery changes after checkout: a later day or a hold | Proposed (2026-12-26) |
| [0024](./0024-disruption-delay-notice-family.md) | the `DISRUPTION_DELAY` notice family and tolerant policy rows | Proposed (2026-12-26) |
