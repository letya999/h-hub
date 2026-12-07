# Admit a pinned assistant through a supervised adapter

Records the Hermes-first decision and the 14c adapter boundary. Owner review pending for admission and reconsideration criteria.

## Context

A scripted answer can pass even when the hub implements its own assistant loop. The real upstream executable and the hub's ownership of admission must both be observable.

## Decision

Task-engine dispatches through `SubmitRun`, `CancelRun` and the restart handshake. The adapter tracks
the admitted run in memory, binds upstream admission and conversation/session IDs, relays model and tool
calls, and reports the result. Task-engine retains job/run state and the durable conversation binding.
Spawn-controller launches containers under a digest and read-only configuration. Harness-specific
inventory, settings, native masks and the approved plugin belong with the adapter. Spawn-controller
renders only the neutral projection and its passport digest; harness-runtime translates them into the
pinned Hermes files before process startup.

The only admitted product today is the official Hermes release in `deploy/hermes-image.ref`. It runs
with level B (rendered allowlist plus inventory check). The child has an explicit environment, project
plugin discovery is disabled and the startup probe inspects what Hermes actually offers. On a pin change
verify release tag and digest, regenerate and review the native inventory, then exercise real process,
cancellation, overlapping owners and session restore. Refuse readiness on inventory drift. Check the
container environment independently of the child allowlist.

Deny admission to every other image or adapter until reviewed. Explicitly reject modes with an
independent outbound path, writable policy or plugin discovery, unmaskable native file/process tools,
unbound callbacks, or a fail-open hook as the sole control. A/B/C means per-call fail-closed
authorization, verified native allowlist, or hub tools only. For any candidate, record the exact version
and rejected mode. Reconsider on a new pin or adapter change with a real negative probe. No archived
comparison qualifies another product for deployment.

Current admission list:

| Candidate | Disposition at this revision | What would change it |
|---|---|---|
| Official Hermes image matching the configured digest | Admitted at level B. Native effects beyond `nothing` and `workspace` require `accept_native_limits`. | A new pin repeats the inventory and session gates. |
| Other Hermes tag, mutable image reference or fork | Denied by the controller's exact pin check. | An owner-reviewed release pin with the real process and inventory evidence. |
| NanoClaw in the SDK-controlled configuration described in the design archive | Denied. A controllable native inventory and scoped external admission have not been demonstrated here. | A pinned configuration that can disable or mediate every native path and passes the same negative checks. |
| Codex, OpenCode, Claude Code and all other unintegrated candidates | Outside the admission list. No h-hub adapter or pin for these products. | Review one concrete version and control level independently of product name. |

Harness-runtime gets the session key from the task-engine run receipt. [Run
receipt](../services/task-engine/internal/svc/report.go), [adapter
use](../services/harness-runtime/internal/svc/runner.go), [pin
check](../services/spawn-controller/internal/svc/ops.go). Render `memory.memory_enabled` and
`memory.user_profile_enabled` false, select no memory provider and refuse the native memory tool even if
requested by the projection. Verify on every Hermes pin change.

## Rejected

A product-name blacklist would silently admit a new harness. Reimplementing the upstream agent loop could pass scripted behavioural tests without exercising an assistant at all.

## Invariants

- `adr.harness-boundary.adapter-ownership` — A harness-specific config or inventory change must have one adapter owner and pass a real pinned-process projection check.
- `adr.harness-boundary.native-memory-off` — The pinned process must expose only h-hub memory and must not load native profile facts.

[Run contract](../contracts/harness/v1/types.go), [child
environment](../services/harness-runtime/internal/hermes/gateway.go), [upstream run
mapping](../services/harness-runtime/internal/hermes/runs.go),
[probe](../services/harness-runtime/internal/svc/inventory.go), [adapter
renderer](../services/harness-runtime/internal/hermes/config.go), [pinned process
e2e](../test/e2e/lifecycle/hermes_test.go).
