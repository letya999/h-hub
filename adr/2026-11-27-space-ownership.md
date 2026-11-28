# Store workspace data outside rendered configuration

Migration design for phase 14c items 15–19. Domain ownership is decided in
[Assign one owner to each domain](2026-11-28-domain-ownership.md).

## Context

The current controller both launches isolated processes and provides workspace and skill content. A backup can recover the databases and resume a conversation while losing user files.

## Decision

Tool-hub owns the durable workspace namespace and file operations. Spawn-controller attaches admitted subpaths to runtimes and workers but does not own their content. Default workspace layout exposes `/config`, `/inbox`, `/vault` and `/skills` read-only and `/files` writable. Scope file operations by authenticated owner, space, digest and declared root. Isolate user content from rendered config at the storage boundary. Preserve checks for foreign space paths, links, reserved roots and concurrent writers when moving the file API.

Skill revisions, choices, receipts and pending publications move after the workspace transfer. The published revision mounted for a consumer is immutable. Stop writers, copy by space, compare manifests, restore into fresh storage and exercise rollback before redirecting callers.

Passport revisions, active digest and attribution stay in spawn-controller. Native conversation state stays split between the Hermes session volume and the task-engine conversation binding. Secret versions, bindings and lease handles stay in credential-broker.

The repository's [CODEOWNERS](../.github/CODEOWNERS) assigns `/adr/` to the owner, and [rule 28](../AGENTS.md) reserves acceptance to the owner. The local files establish that review assignment. Branch-protection settings and PR approval are separate evidence.

## Rejected

Sharing database write access during transfer would hide who can reconcile a partial publication. Keeping user files in a disposable render tree makes retention depend on deployment details.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.space-ownership.workspace-survives-restore` — A file written before cutover must survive config regeneration, runtime replacement and restore into fresh volumes.

[14c sequence](../docs/phases/14c-brief.md), [workspace paths](../services/spawn-controller/internal/svc/workspace_access.go), [default layout](../services/spawn-controller/internal/svc/platform/layer/workspace.yaml), [workspace isolation checks](../services/spawn-controller/internal/svc/workspace_test.go), [skill ownership correction](2026-11-27-agent-skills.md).
