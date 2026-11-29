# Architecture

This document describes only what exists in the repository and runs.
A service appears here when its code appears; target state lives in
phase briefs and `docs/vision.md`, never in this file.

## Services

One binary, one database, one contract, one set of state machines per
service (rules 7-9). Details and owned state in each service README.

| Service | Zone | Database | Owns |
|---|---|---|---|
| identity-hub | control | postgres | principals, tokens, service keys |
| task-engine | control | postgres | jobs, runs, conversation queues |
| spawn-controller | control | postgres | spaces, runtimes, workers, passports; the only Docker socket |
| channel-hub | edge | postgres | channel intake, outbox, delivery |
| tool-hub | agent | postgres | tool admission, owner requests, terminal sessions, workspace files, skill registry and projections |
| model-gateway | egress | postgres | model routes, spend reservations |
| credential-broker | secret | sqlcipher | secrets at rest, leases |
| harness-runtime | space | none | the adapter over pinned Hermes, inside spawned containers |

Declared in the descriptor but not yet built: proactive-engine,
memory-hub, ingress-gateway, egress-gateway. They have no code, no
clients and no rows above.

## Zones and networks

Six zones are declared in `deploy/descriptor.yaml`: control, agent,
edge, secret, egress, space. `deploy/compose.yaml` is generated from
the descriptor. Space-zone containers have no route to any database
and receive no database credentials (`TestSpaceNoDB`).

## Reachability and operation matrix

Docker networks are broad inside the control plane: every deployed
control, agent, edge, secret and egress service can open TCP to the
other service endpoints on `hhub`. That reachability is not authority.
Authority is only the directed descriptor operation shown here. The
space bridge is narrow: a runtime can open TCP only to the four
declared space-bridge peers below; the database and unrelated control
services are running but unreachable
(`TestSpaceTCPMatchesDescriptorMatrix`). `TestServiceEdgeMatrix` checks
the positive and negative operation axes with one valid service identity.

| Source -> destination | Expected TCP reachability | Descriptor-authorized operation |
|---|---|---|
| harness-runtime (space) -> task-engine | yes on the space bridge | `ReportRun` |
| harness-runtime (space) -> model-gateway | yes on the space bridge | `Complete` |
| harness-runtime (space) -> tool-hub | yes on the space bridge | `AdmitCall`, `Projection`, `Invoke`, `SkillPrompt` |
| harness-runtime (space) -> spawn-controller | yes on the space bridge | none; network membership is bidirectional, but no reverse operation is declared |
| harness-runtime (space) -> postgres, identity-hub, channel-hub, credential-broker | no | none |
| identity-hub -> any peer | yes in the control plane | none |
| credential-broker -> any peer | yes in the control plane | none |
| spawn-controller -> credential-broker | yes | `AcquireSkill`, `Revoke` |
| spawn-controller -> tool-hub | yes | `Projection`, `NotifyProjection`, `PrepareWorkspace`, `PurgeWorkspace`, `PrepareSkillWorker` |
| spawn-controller -> harness-runtime | yes on the space bridge | `PrepareRestart` |
| task-engine -> identity-hub | yes | `MintRunToken` |
| task-engine -> spawn-controller | yes | `ResolveSpec`, `EnsureRuntime`, `ReleaseRuntime` |
| task-engine -> channel-hub | yes | `Alert` |
| task-engine -> harness-runtime | yes on the space bridge | `SubmitRun`, `CancelRun` |
| task-engine -> tool-hub | yes | `CreateRequest`, `GetRequest`, `BindRequest` |
| tool-hub -> spawn-controller | yes | `ResolveSpec`, `EditConfig`, `RestartRequest`, `SkillImage`, `ClaimWorker`, `WorkerLease`, `VerifyWorker` |
| tool-hub -> identity-hub | yes | `Resolve` |
| tool-hub -> channel-hub | yes | `DeliverRequest`, `RetractRequest` |
| tool-hub -> task-engine | yes | `GetRequestTurn` |
| channel-hub -> identity-hub | yes | `LinkConfirm`, `Resolve`, `MintLinkToken` |
| channel-hub -> task-engine | yes | `CreateJob`, `GetJob`, `ListJobs`, `CancelJob` |
| channel-hub -> spawn-controller | yes | `WatchdogStatus`, `SetModel` |
| channel-hub -> model-gateway | yes | `Usage`, `Routes` |
| channel-hub -> credential-broker | yes | `Acquire`, `Revoke` |
| channel-hub -> tool-hub | yes | `AnswerRequest`, `ListConnectors`, `DeleteConnector` |
| model-gateway -> spawn-controller | yes | `ResolveSpec` |
| model-gateway -> credential-broker | yes | `Acquire`, `Revoke` |
| operator -> identity-hub | yes | `ActAs`, `CreatePrincipal`, `DeactivateHuman`, `LinkBegin` |
| operator -> task-engine | yes | `CreateJob`, `GetJob`, `ListJobs`, `CancelJob`, `RetryJob`, `UnquarantineJob`, `SetHold`, `GetRun` |
| operator -> spawn-controller | yes | `CreateSpace`, `GetSpace`, `DestroySpace`, `DrainRuntime`, `SubmitLayers`, `Preview`, `Activate`, `Rollback`, `Explain` |
| operator -> tool-hub | yes | `SkillSource`, `RecipeImport`, `ListConnectors`, `DeleteConnector` |
| operator -> channel-hub | yes | `Inject`, `ReadOutbox` |
| operator -> model-gateway | yes | `Usage`, `Routes` |
| operator -> credential-broker | yes | `SetSecret`, `ListConnections`, `Snapshot`, `SetSkillCredential`, `BindSkill` |
| any deployed control-plane service -> identity-hub | yes | `IssueServiceToken` only as proof-of-key bootstrap, not a descriptor edge |
| task-engine -> spawn-controller `WatchdogStatus` | yes | none; forbidden despite TCP reachability |

## How services talk

- HTTP contracts with a service token, a timeout and an idempotency
  key. Undeclared operations are refused with a valid service identity
  (`TestServiceEdgeMatrix`); forged tokens are refused (`TestForgedToken`).
- The edge inventory is data: descriptor edges render the grants each
  service key receives (`TestRenderEdges`). A new inter-service
  operation starts with an edge in the descriptor (rule 31).
- Endpoint addresses are data too: each deployed service declares its
  endpoint in the descriptor. Compose renders `HHUB_ENDPOINTS`, install
  materializes `/etc/hhub/endpoints`, and service config plus `hubctl`
  resolve names only from that table.
- No shared files, no foreign databases, no identity from headers. The
  single exception is the SELECT-only `watchdog_ro` role on the `fsm`
  schema.
- `hubctl` is a thin contract client without domain logic; only its
  `init` and `doctor` commands open Postgres (rule 10).

## State

State changes only through `fsm.Transition`: optimistic CAS on
`fsm.machines`, history and outbox rows in the same transaction
(`TestCASRace`). Every non-final state carries a deadline and a next
actor. Killed work refuses blind retry (`TestKillUncertain`); a
missing database refuses startup
(`TestStoreMissingDatabaseRefusesStartup`); a settled job survives a
stack restart without reopening (`TestStackRestart`).

## Containers

spawn-controller is the only service that touches the Docker Engine
API; nothing else gets the Docker socket (rule 11), checked against the
running mount table in `TestProductDockerSocketOnlySpawnController`.
Self-contained container creation tests use the isolated daemon in the
compose `test` profile rather than the host engine. The descriptor
provides the render volume to spawn-controller and the durable workspace
and projection volumes to tool-hub. The same running mount check verifies
that each of these three volumes has exactly one writable service owner
and that product services cannot mount the Postgres volume. Tool-hub
prepares space-scoped paths for Docker to attach. The selected skill
directory and pinned worker
revision are read-only
(`TestWorkspaceFileAccess`, `TestSkillsLiveCatalog`,
`TestSkillExecutionCredentials`). Runtimes launch
from pinned digests (`TestSpecDigestBindsImage`,
`TestHermesPinnedProcess`) and never without a committed intent row.
Terminal workers are separate per-profile containers claimed through
tool-hub (`TestWorkerClaimAndDestroy`). `keydist` renders the single
worker-policy entry in the descriptor into the key volumes of both
consumers (`TestWorkerPolicyDistributedToBothConsumers`). The Hermes image pin is
verified against the official release before the stack builds
(`tools/hermes/verify-pin.sh`). Spawn-controller renders only the neutral
tool projection and its passport digest; harness-runtime owns the pinned
Hermes schema and inventory and translates that projection before starting
the upstream process (`TestWriteConfigTranslatesNeutralProjection`).

## The end-to-end path

Message in, answer out:

1. channel-hub intake deduplicates the update and calls
   `task-engine.CreateJob` with the update id as idempotency key.
2. task-engine queues per conversation, mints a run token at
   identity-hub, ensures a runtime at spawn-controller and submits the
   run to harness-runtime.
3. harness-runtime drives the pinned Hermes process; model calls go
   out through model-gateway (`TestForgedRunTokenRefused` refuses a
   call without a valid run token), tool calls through tool-hub
   admission.
4. Receipts return to task-engine; channel-hub delivers the answer to
   the originating conversation.

Tenant isolation on this path is exercised with three users in
`TestMockChannelThreeUsers`.

## Platform data

The capability catalog, the leaf schema registry, platform layer
documents and the toolset registry are YAML embedded in service
binaries — ownership and cross-checks in `docs/platform-data.md`; the
passport model itself in `docs/passports.md`.
