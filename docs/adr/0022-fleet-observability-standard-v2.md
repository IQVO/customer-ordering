# ADR 0022: Fleet observability standard v2

## Status

Accepted (2026-12-25). Extends [ADR 0007](./0007-fleet-observability-standard.md).

## Context

ADR 0007 gave the service traces, metrics and correlated logs, but left holes: no
client span or trace propagation on the calls to delivery-promise, no database
spans or pool metrics, no span for a publish or an MCP tool call, `/readyz` in
traces and RED metrics, consumer failure lines without a trace id, and decode
errors that quoted the event payload into logs, span status and the
`x-dlq-error` header.

## Decision

1. **One HTTP chain**, `internal/adapters/httpobs`, on every router: RequestID,
   otelchi, request duration and active requests, request log, Recoverer.
   `/healthz` and `/readyz` are excluded from all of them.
2. **delivery-promise client** wraps its transport in `otelhttp`. A query string
   is set aside before the span, so it never reaches `url.full`.
3. **Every pgxpool** has the `otelpgx` tracer (no parameter values) and pool stats.
4. **Kafka:** one `<topic> publish` producer span per message, relay and
   dead-letter alike, with `traceparent` replaced so the consumer continues from
   it. Consumer failure lines carry the failed consume span's ids.
5. **Agent surfaces:** one `mcp.tool <name>` span per `tools/call`; A2A and MCP
   span names are bounded to the registered set, and span status never carries
   caller-supplied text.
6. **Decode errors** are described by `internal/adapters/decodeerr`, which names
   the kind of failure and field and never quotes what was being decoded.
7. A fitness test fails the build on a JSON log handler without trace ids or a
   pool without a tracer.

## Consequences

- The `x-dlq-error` header of an undecodable message now says what kind of
  failure it was, not the payload; the dead-lettered value is still the original.
- The nginx frontend has no browser telemetry (RUM); that is not part of this
  decision.
