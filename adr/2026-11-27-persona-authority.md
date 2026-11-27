# Keep persona editing separate from skills and configuration

Design draft without a scheduled consumer. The catalog reserves `persona.edit_own`.

## Context

The template seeds `soul.md` and `agents.md`; these instructions are distinct from a tool permission, harness configuration and an executable skill package.

## Decision

Keep persona scoped to its space. The future edit path must resolve the current owner and base revision, check `persona.edit_own`, and publish only explicitly designated persona documents. Retain prior revision and attribution so a mistaken edit can be reversed. The model may see the resulting instructions. Those bytes confer no tool authority. Changing a persona must never be an alternative route to edit grants, plugin settings or skills.

Today template Markdown is compiled into `workspace.files`. There is no dedicated persona editor in the managed registry. Before choosing its writer, decide whether the canonical persona remains an authored workspace leaf or moves to a durable workspace document. Name one writer and define how template seeding, subsequent edits, respawn and rollback interact. No second mutable copy. The new reader must not silently overwrite an edited persona from the template.

Entry criteria: user A cannot edit B, independent skill/workspace grants cannot edit persona, stale revisions conflict, and a successful edit survives a restart without changing the available tools.

## Rejected

Reusing `skills.edit_own`, `workspace.write` or unrestricted config edits would give a permission a different meaning from its catalog entry.

## Invariants

Acceptance is deferred until a consumer is scheduled. See the [proof register](../docs/invariants.md).

- `adr.persona-authority.own-document` — A caller without the dedicated persona grant must be refused even if it can edit workspace files or skills.

[Template seeding](../services/spawn-controller/internal/svc/docs.go), [current model context](../services/harness-runtime/internal/svc/model_context.go), [deferred consumer](../docs/invariants.md).
