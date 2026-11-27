# Give memory-hub sole authority over a space vault

Phase 17 design draft. There is no deployed memory-hub consumer for the three catalog rights.

## Context

In v0, independent capture, nightly jobs and editable summaries could disagree about which memory was authoritative or who approved a durable edit.

## Decision

Memory-hub owns one Markdown/git vault per space. It records a durable ingest receipt before acknowledgement. Every accepted fact carries provenance. Capture, search and propose have distinct grants. A search is scoped to the space and returns bounded source evidence. A proposal names a base revision and changes the governed record only after owner confirmation. Secret-like material is excluded before persistence and event creation. Soft-forget hides a fact from recall while retaining its tombstone and history.

Keep the search index rebuildable from the vault. Pre-turn recall pins its evidence to the run. Consolidation is an idempotent request from a scheduled system task. Keep the scheduler outside memory-hub. For a cross-store mutation, persist its operation intent, commit the file revision with the same ID, then mark applied. After interruption reconcile against that ID before writing again.

Entry criteria: demonstrate absent and revoked grants, no cross-space recall, index rebuild, a refused proposal leaving the vault byte-identical, and restart between file commit and receipt. Keep the present catalog entries deferred until a real consumer and mock-channel e2e exist.

## Rejected

Letting each harness persist private memory would bypass provenance and make restore depend on the selected assistant. A second authoritative search store introduces a reconciliation problem.

## Invariants

Acceptance is deferred to phase 17. See the [proof register](../docs/invariants.md).

- `adr.memory-authority.confirmed-revision` — A refused, expired or stale proposal must not change the vault or appear as an approved memory.

[Deferred capabilities](../docs/invariants.md), [phase plan](../docs/phases/plan.md), [catalog](../services/spawn-controller/internal/svc/platform/capabilities.yaml). Design basis: h-hub blueprint §2.6, including the later deferral of the human vault editor.
