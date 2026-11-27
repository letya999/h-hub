# Reconcile only resources owned by this installation

Records the controller's reconciliation model and the remaining phase 21 safety criteria. Owner review pending.

## Context

On a shared Docker daemon an unreferenced image or volume can still belong to someone else. A stalled operation can also create a short gap between registry and daemon observations.

## Decision

Spawn-controller compares observed Docker objects to its durable registry. Runtime candidates carry managed/runtime labels, a matching name and installation network. Worker reconciliation compares registered key and generation and confirms absence before reuse. Session volumes must belong to a specific installation and space. Retain them while the space exists. A failed registry lookup aborts removal. Record the object and reason when cleanup succeeds.

Require installation-level attribution, a minimum age and a current registry check before destructive cleanup. Explicit destruction of a known resource is a separate path. Preserve active and retained generations, space data, snapshots and unrelated installations. Treat capacity alarms as signals for scoped reclamation. The current orphan paths do not implement the age contract; check volume attribution separately from runtime network membership.

The `images` recipe still invokes global `docker image prune -f`. Its filter for dangling images has daemon-wide scope. Verify the production janitor and operator/build cleanup against two installations and a foreign dangling image before approving either for shared hosts.

The volume inventory currently accepts any volume on the daemon with the managed label and a space label. It compares that space to the local database. A stopped second installation can therefore lose an unused session volume during reconciliation by the first. This is also relevant to restore drills sharing the daemon. Require a matching installation identity at creation, inventory and deletion. [Volume inventory](../services/spawn-controller/internal/backend/docker.go), [space lookup](../services/spawn-controller/internal/svc/janitor.go).

## Rejected

A Docker name prefix or global prune cannot establish ownership. Suppressing reclaim errors makes a paused worker appear to have recovered RAM.

## Invariants

Acceptance is deferred to phase 21. See the [proof register](../docs/invariants.md).

- `adr.orphan-janitor.installation-scope` — Cleanup must preserve a foreign installation's unreferenced resources and a newly created local object inside its creation grace period.

[Runtime and volume reconciliation](../services/spawn-controller/internal/svc/janitor.go), [worker reconciliation](../services/spawn-controller/internal/svc/worker_loops.go), [backend filters](../services/spawn-controller/internal/backend/docker.go), [volume e2e](../test/e2e/lifecycle/orphan_volume_test.go), [build recipe](../justfile).
