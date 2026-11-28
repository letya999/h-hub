# Assign one owner to each domain

Status: accepted (owner decision, 2026-11-28).

## Context

Spawn-controller currently launches containers and also serves workspace
files, stores the skill registry and renders Hermes configuration. The
adapter probes Hermes without owning the inventory or masks it depends on.
That split hides the writer during backup, restore and cutover. The owner
correction in [Agent Skills](2026-11-27-agent-skills.md) directs the skill
registry and workspace file operations to tool-hub. This decision fixes the
owners before the data transfer; the transfer itself is phase IV.

## Decision

| Domain | Owning service, deciding format and behavior | Writer at target | How other services receive it |
|---|---|---|---|
| Workspace files and the skill registry | tool-hub | tool-hub. An admitted worker may write only inside its delegated writable workspace mount; it never writes the registry. | File operations, inventory, resources and immutable skill projections through tool-hub contracts. Spawn-controller receives only a scoped mount/projection plan and attaches it. |
| Hermes configuration format, native tools, masking and plugins | harness-runtime | harness-runtime | Spawn-controller passes a neutral tool projection with its passport digest. The adapter translates it into Hermes configuration and keeps the applied configuration read-only to the Hermes process. No other service understands the Hermes schema. |
| Passport compilation and digest, container lifecycle and worker leases | spawn-controller | spawn-controller | Consumers use ResolveSpec, EnsureRuntime, ClaimWorker and WorkerLease contracts with the digest. No service reads the tables, Docker state or worker generation state directly. |
| Secrets and leases of access to secrets | credential-broker | credential-broker | Consumers use Acquire, AcquireSkill and Revoke under their service token. Secret bytes leave the broker only in the scoped lease response; no service reads broker storage. |

Current and target placement differ only where a transfer is already
owner-directed:

| Domain | Current placement | Target placement |
|---|---|---|
| Workspace files | Spawn-controller file API. Bytes live under `workspaces/<space>` in the `hhub-render` volume; writable runtime mounts can change them. | tool-hub owns file operations and the durable workspace namespace. Rendered configuration and user files are separate. |
| Skill registry | Spawn-controller Postgres plus projected trees in the same render/workspace storage. | tool-hub Postgres plus immutable projected trees it owns. |
| Hermes knowledge | Spawn-controller renders `config.yaml` and `tools.json` and embeds the native inventory; harness-runtime probes the result. | harness-runtime owns schema, inventory, masks, context parameters, loopback addresses, plugin selection and plugin timeout. |
| Passports, containers and worker leases | Spawn-controller Postgres, the Docker Engine API and worker state machines. | Unchanged. |
| Secrets and secret leases | credential-broker SQLCipher and its lease book. | Unchanged. |

Affected state and access:

| State or volume | Current access | Target access |
|---|---|---|
| spawn-controller tables `spaces`, `runtimes`, `intents`, `layer_revisions`, `effective_specs`, `activations` | spawn-controller read/write; contract reads for others | unchanged |
| spawn-controller tables `skill_revisions`, `skill_selections`, `skill_imports`, `skill_sources`, `skill_choices`, `skill_change_receipts` and view `visible_skill_revisions` | spawn-controller read/write | copied into the tool-hub database; tool-hub read/write. No dual-write interval. |
| tool-hub table `skill_session_catalogs` | tool-hub read/write cache | unchanged; it is a cache, not the registry |
| `fsm.outbox` rows with topic `project-skill` | spawn-controller writes in the same transaction as a skill change | transferred or drained with the skill registry; the new writer owns later rows |
| `hhub-render` volume | spawn-controller read/write at `/render`; runtimes mount selected subpaths read-only or workspace-writable | rendered configuration only. Spawn-controller writes it; harness-runtime reads it read-only. User workspace bytes are absent. |
| Durable workspace volume | does not exist yet | tool-hub read/write. Spawn-controller attaches only admitted subpaths to runtime or worker containers; a worker writes only paths its passport marks writable. |
| `hhub-space-worker-sockets` volume | tool-hub read/write, spawn-controller read-only; worker containers write their own slot | unchanged |
| credential-broker SQLCipher volume `broker-data`, tables `meta`, `credentials`, `versions`, `skill_bindings`, `audit_events` | credential-broker read/write; backup reads snapshots | unchanged |

Transfer order in phase IV is first workspace files, then skills. Stop the
current writers, copy per space, compare manifests or revision digests,
rehearse restore and rollback, then switch callers. Skill revisions,
choices, receipts and pending publications move together only after the
workspace cutover is stable. Passport, container, worker and secret state
do not move.

## Rejected

- Keeping the registry in spawn-controller because it mounts the result:
  the compute owner would still decide package content and user file truth.
- Copying skills before workspace files: skill projections depend on the
  workspace mount boundary and would inherit an unproven storage move.
- Letting services read owner tables directly during transfer: the second
  reader hides which writer reconciles a partial copy.

## Invariants

Acceptance is deferred to phase 14c item 19. See the
[proof register](../docs/invariants.md).

- `adr.domain-ownership.single-writer` — A direct write or storage mount
  outside the owning service must be refused in CI or at service startup.

[Storage migration design](2026-11-27-space-ownership.md),
[skill ownership correction](2026-11-27-agent-skills.md),
[skill cutover design](2026-11-27-skill-cutover.md),
[harness boundary](2026-11-27-harness-boundary.md),
[14c sequence](../docs/phases/14c-brief.md).
