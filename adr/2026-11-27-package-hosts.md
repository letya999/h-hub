# Build a reviewed recipe once and run its pinned output

Phase 18 design draft. Package build and recipe-host checks remain deferred.

## Context

An ordinary offline worker cannot also be a general package installer. Different trust and network requirements apply to fetching dependencies and executing a user's task.

## Decision

A recipe identifies one OCI digest or an exact package ecosystem, name, version, lock hash and base-image digest. At recipe approval spawn-controller coordinates one build per key. Fetch only through the declared registry path and check lock integrity. Build from a platform-owned template without network, within a bounded deadline, and record the resulting digest. A runtime claim starts the reviewed image. Changing a base or lock triggers a fresh build and tool-inventory review.

Record permitted runtime host/port pairs in reviewed recipe data. Intersect them with passport restrictions at egress. The build-time registry allowance applies only to the fetch stage. An approved package or host does not automatically authorize a tool, secret or a network expansion. Keep image ownership, live references and eviction in the controller's registry.

Entry criteria: unapproved build refused, changed lock detected, concurrent duplicate requests produce one build, undeclared host refused, and ordinary claim does no fetch or build. A successful offline terminal compilation in phase 14 supplies no evidence for these cases.

## Rejected

Running a repository Dockerfile or an unpinned package installer during claim gives unreviewed content control over both the build and runtime environment.

## Invariants

Acceptance is deferred to phase 18. See the [proof register](../docs/invariants.md).

- `adr.package-hosts.reviewed-build` — An unreviewed or changed package lock must never produce a runnable approved worker generation.

[Deferred system invariants](../docs/invariants.md), [phase plan](../docs/phases/plan.md), [current offline worker](../services/spawn-controller/internal/backend/worker_spec.go). Design basis: h-hub blueprint §2.12.
