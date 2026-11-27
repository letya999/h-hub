# Assign one writer to each kind of space data

Owner-directed target in phase 14c items 5, 9 and 15–19. Matrix awaiting owner review. Migration is open.

## Context

The current controller both launches isolated processes and provides workspace and skill content. A backup can recover the databases and resume a conversation while losing user files.

## Decision

| State | Current writer and location | Writer after cutover | Lifetime and reader |
|---|---|---|---|
| Passport revisions, active digest and attribution | Spawn-controller, its Postgres database | Spawn-controller | Durable. Services resolve a scoped policy view. |
| User workspace files | Spawn-controller file API, `workspaces/<space>` in the render volume. An admitted worker can write its writable mounts. | Tool-hub owns file operations and the durable namespace. Spawn mounts admitted subpaths. | Retain across runtime/worker replacement and config re-render. Explicit space destruction is a separate operation. |
| Skill revisions, choices, receipts, pending publications | Spawn-controller database and projected trees | Tool-hub | Persist per space. The published revision mounted for a consumer is immutable. |
| Harness configuration, masks and plugin settings | Controller renders Hermes files. Harness-runtime starts and probes the process. | Harness-runtime owns format and rendering. Spawn-controller delivers the read-only view. | Rebuild from the admitted policy and pin. |
| Native conversation state | Hermes writes its session volume. Task-engine owns the hub conversation binding. | Same split | Survives respawn. Archive sessions for restore. |
| Secret versions, bindings and lease handles | Credential-broker SQLCipher plus a process-local lease book | Credential-broker | Durable values and audit. Expiring lease handles stay ephemeral. |

Default workspace layout exposes `/config`, `/inbox`, `/vault` and `/skills` read-only and `/files` writable. Scope file operations by authenticated owner, space, digest and declared root. Isolate user content from rendered config at the storage boundary. Preserve checks for foreign space paths, links, reserved roots and concurrent writers when moving the file API. Stop writers, copy by space, compare manifests, restore into fresh storage and exercise rollback before redirecting callers.

The repository's [CODEOWNERS](../.github/CODEOWNERS) assigns `/adr/` to the owner, and [rule 28](../AGENTS.md) reserves acceptance to the owner. The local files establish that review assignment. Closing item 5 requires an actual owner review of this matrix. Branch-protection settings and PR approval are separate evidence.

## Rejected

Sharing database write access during transfer would hide who can reconcile a partial publication. Keeping user files in a disposable render tree makes retention depend on deployment details.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.space-ownership.workspace-survives-restore` — A file written before cutover must survive config regeneration, runtime replacement and restore into fresh volumes.

[14c sequence](../docs/phases/14c-brief.md), [workspace paths](../services/spawn-controller/internal/svc/workspace_access.go), [default layout](../services/spawn-controller/internal/svc/platform/layer/workspace.yaml), [workspace isolation checks](../services/spawn-controller/internal/svc/workspace_test.go), [skill ownership correction](2026-11-27-agent-skills.md).
