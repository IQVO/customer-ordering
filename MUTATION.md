# Mutation testing

Tool: gremlins v0.6.0, configuration `.gremlins.yaml` (workers 1, timeout-coefficient 30, thresholds
efficacy 99 / mutant-coverage 99, plain numbers so the gate is live; gremlins fails when the measured
value is <= the threshold, so every package must measure at least 99.01%). Thresholds are never lowered.

## What runs where

| Job | Target | Packages |
|---|---|---|
| `mutation-fast` (every push / PR, blocking, 30 min, `ulimit -v 4000000`) | `make mutation` | one `gremlins unleash` per package: every `./internal/domain/*/` (`customerorder`, `notice`, `shared`, `shipto`, `shopper`) and `./internal/analytics/report` |
| `mutation` (weekly schedule / dispatch) | `gremlins unleash ./internal/domain` | the domain layer as a whole |

The class-A packages of PBT.md "Model-based coverage" (`customerorder`, `shopper`, `notice`) are all in
the PR loop; so are the value-object packages and the analytics rules. The Makefile's `mutation` target
is the single list: before this change the CI job looped `./internal/domain/*/` itself and so skipped
`./internal/analytics/report`, which `make mutation` gated locally (drift). CI now runs `make mutation`.
The `ulimit -v` cap turns a runaway mutant (a negated loop guard that appends without bound) into a
KILLED one instead of a runner that runs out of memory.

## Per package, before / after the model-based wave

Measured locally on macOS after `go clean -testcache`, private GOCACHE, `gremlins unleash <pkg>` with the
repo's `.gremlins.yaml` (before: a `git archive` copy of origin/develop at 1165e1a; after: this branch).

| Package | Before (origin/develop) | After (this branch) | Gate 99 / 99 |
|---|---|---|---|
| `internal/domain/customerorder` | 205 killed / 0 lived / 0 not covered; 100% / 100% | 205 / 0 / 0; 100% / 100% | pass |
| `internal/domain/notice` | 26 / 0 / 0; 100% / 100% | 26 / 0 / 0; 100% / 100% | pass |
| `internal/domain/shared` | 49 / 0 / 0; 100% / 100% | 49 / 0 / 0; 100% / 100% | pass |
| `internal/domain/shipto` | 21 / 0 / 0; 100% / 100% | 21 / 0 / 0; 100% / 100% | pass |
| `internal/domain/shopper` | 22 / 0 / 0; 100% / 100% | 22 / 0 / 0; 100% / 100% | pass |
| `internal/analytics/report` | 33 / 0 / 0; 100% / 100% | 33 / 0 / 0; 100% / 100% | pass |

Every package was already at 100% (the 2026-11-15 ratchet), so the new model and property tests do not
move the scores: gremlins' operators (boundaries, negations, arithmetic) were all killed by the example
tests already. What the model tests add is what gremlins cannot generate: wrong-state transitions, a
guard dropped from a compound condition, rule-order changes and wrong payload fields; each new property
was checked against such a hand mutation (PBT.md "Model-based coverage"). No equivalent mutants; no
package is left out of the loop.

The model tests make each mutant's test run longer (`customerorder` took ~17 minutes locally under a
load average above 150 from sibling jobs, against ~5 minutes before); on an idle runner the whole loop
stays well inside the 30-minute job timeout.
