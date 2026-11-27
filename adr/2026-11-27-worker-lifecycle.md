# Fence every worker lease by generation

Records the phase 14 lifecycle. Freeze, memory admission and session renewal require 14c evidence.

## Context

A slow stop or retry can overlap the next request for the same space. A lease expiry or a successful pause says nothing about command completion or released memory.

## Decision

Spawn-controller keys a worker by tenant, space, profile and effective digest. Persist the intent before external creation. `absent → starting → leased` records readiness. `leased → idle` releases capacity for reuse of that worker, `idle → leased` reacquires it, and a renewed lease stays `leased`. Stop from starting, leased or idle goes through `stopping`. Confirmed absence returns to `absent`. An unconfirmed stop enters `quarantined` and the janitor rechecks the same generation. Keep it counted until absence is established.

The present machine uses 30 s for start and stop, 30 min leases, 2 min idle and a 2 h maximum generation age. Capacity admission serializes counts of non-absent intents against installation and user limits. The code does not measure a fleet working set or reserve 25% of RAM there. Tool operations renew on observed activity, which is insufficient for a still-running command after a quiet period.

Freeze requires a positive idle observation and a wake before the next operation. At `0ec74a8` freeze used only lease age, and unsuccessful kernel writes could return success. The concurrent 14c change also asks cellinit about running sessions and propagates a reclaim error. A live but idle interactive shell and an actively computing foreground command can both have a running session. Verify that an idle PTY can freeze and resume and that a command starting during inspection cannot be paused as idle. Separately measure memory recovered on a supported host and record unavailable reclaim explicitly.

## Rejected

Treating an expired lease as confirmed death would allow simultaneous generations. Counting paused CPU time as reclaimed bytes would overcommit the host.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.worker-lifecycle.freeze-only-idle` — A quiet but active command must finish across the freeze interval. An idle session must wake in its original generation.

[Machine](../services/spawn-controller/internal/worker/machine.go), [admission](../services/spawn-controller/internal/worker/capacity.go), [freeze decision](../services/spawn-controller/internal/svc/worker_loops.go), [reclaim](../services/spawn-controller/internal/backend/worker.go), [quarantine e2e](../test/e2e/lifecycle/worker_quarantine_test.go#TestWorkerStopQuarantine).
