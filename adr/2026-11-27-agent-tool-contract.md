# Design model tools around a user action

Design draft for owner review. The registry and projection already exist. The conformance criteria below extend their checks.

## Context

The v0 charter grew out of duplicate schemas, tools named after transport endpoints and unbounded results. H-hub can keep these lessons with one small registry owned by tool-hub.

## Decision

Give each model tool one recognizable intent and a stable, domain-oriented name. Reuse the family's vocabulary. Say when to call it, its effect, and what to do with its result. Keep operator operations out of the listing. Prefer an existing file or terminal operation for a workflow expressible from those primitives. A skill may teach that workflow. It confers no authority.

The registry supplies the projected name, description, typed parameters and capability. Mark required fields, exclusive command forms, enums, defaults, units and bounds where the executor enforces them. Validate at execution too. Return a bounded answer, a cursor or receipt for continuation, and a concrete outcome. A pending owner request, running process or uncertain effect must remain distinguishable from success. Omit secret material and infrastructure diagnostics.

Change the schema, executor, prompt guidance and negative contract examples together. Check direct invocation and the real model projection on the same revision. Treat a renamed tool, a newly required parameter or a changed meaning as a release migration. H-hub currently versions this data with its binary.

The stored model projection is currently keyed only by passport digest. It also depends on the tool registry embedded in the running binary. A catalog-only release can therefore return the previous schema for an unchanged space. Recompute on upgrade, bind cache identity to both inputs, or remove the persistent cache. [Projection lookup](../services/tool-hub/internal/svc/ops.go), [cache](../services/tool-hub/internal/svc/store.go).

## Rejected

Mirroring each HTTP route into a model tool makes internal cleanup a breaking UI change. Copying v0's whole verb list or its catalog-release mechanism would introduce constraints without a consumer here.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.agent-tool-contract.shape-parity` — The model schema must reject a terminal request supplying both command forms, as its executor does.

[Registry](../services/tool-hub/internal/svc/platform/toolsets.yaml), [projection tests](../services/tool-hub/internal/svc/toolsets_test.go), [terminal argument validator](../contracts/worker/v1/exec.go). For example, the terminal schema currently lists both command forms as optional with no exclusive-choice constraint. Phase 14c can exercise that discrepancy with a schema-to-executor case.
