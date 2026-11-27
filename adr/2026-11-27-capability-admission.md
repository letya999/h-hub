# Grant a capability and select its executor independently

Records the phase 9 policy decision. Owner review pending.

## Context

A model can remember a tool name after its owner changes permissions. The vocabulary of possible rights, the tools advertised and the decision to execute have different lifetimes.

## Decision

Spawn-controller embeds a closed platform catalog. A capability is an unconditional right with a name, summary and rationale. Its name is versioned with the platform release. Adding it grants nothing. Removing it invalidates referencing layers on compile, including a template or historical composition used for rollback. Review stored spaces before removing or renaming a name. There is no independent catalog revision protocol. Passport change effects (`live`, `respawn`, `recreate`) belong to leaves. Native tool effects such as `network` or `process` describe execution risk. Neither supplies a grant.

Tool-hub owns the registry of toolsets, provider dispatch, schemas and each member's required capability. It resolves the effective spec at projection and admission. A managed tool needs its toolset selected for `toolhub` and its declared capability granted. Projection omits ungranted tools. A direct invoke checks again and records a decision even when a client remembers an old name. A run token binds run and launch digest. The receipt also records the digest actually consulted. The registry separately projects native selections under `tools.use`; native execution has the adapter's declared control level.

Only the compiled grants authorize the agent. A tool description, an approval, a cached projection or a skill can narrow the path or ask the owner. None can add a capability. Neither grant documents nor a grants editor belong in the model surface. The current catalog describes `tools.use` as an overall switch while managed admission tests the individual capability. Resolve that disagreement before relying on it as a global stop.

## Rejected

Making a toolset an entitlement would grant every future tool added to the set. A second rights dictionary in tool-hub would allow catalog and admission to evolve independently.

## Invariants

Unit proof executed on this working tree. See the [proof register](../docs/invariants.md).

- `adr.capability-admission.known-grant` — Compilation rejects an unknown layer grant and identifies the affected space and capability.

[Catalog](../services/spawn-controller/internal/svc/platform/capabilities.yaml), [registry gate](../tools/gates/capabilities.go), [projection and decision](../services/tool-hub/internal/svc/toolsets.go), [fresh admission](../services/tool-hub/internal/svc/admit.go), [revocation e2e](../test/e2e/capability/capability_test.go#TestGrantRevocation).
