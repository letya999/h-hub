# spawn-controller

## Purpose

The only service that touches containers: it owns spaces, compiles
minimal passports into the effective spec with one digest, and drives
the Runtime and Worker machines through the Docker Engine API.

## Zone and neighbors

Core zone, plus it launches space-zone containers. Called by `hubctl`
(owner-scoped space ops) and task-engine (`ResolveSpec`, `EnsureRuntime`,
`ReleaseRuntime`). Calls task-engine back only via edges declared in
the descriptor; no service calls out to the model — the space-zone
network edge reaches `scripted-model` per the models passport.
Cross-owner space reads and destroys are refused
([TestJobToAnswer](../../test/e2e/lifecycle/e2e_test.go)).

## Owns

`spaces`, effective-spec digests, `runtimes` and the `intents`
worker-intent registry in its own database; the Docker socket (the
only holder); the Runtime FSM; neutral rendered launch data under the
`hhub-render` volume; and the watchdog tick row in `fsm`. Tool-hub owns
workspace files and skill projections, and harness-runtime owns the
harness-specific schema and inventory.

The controller streams the approved skill directories from the pinned
Hermes image to tool-hub through `SkillImage`.
[Bundled skill scenario](../../test/e2e/channel/skill_sources_test.go).

Worker claims bind the authenticated tenant, space, profile and
passport digest. Launch reads the installed image ID pinned at controller
startup and the workspace layout from the owned passport.
[Worker lifecycle scenario](../../test/e2e/lifecycle/worker_test.go).

## Contracts

Implements `contracts/spawn/v1` (`CreateSpace`, `DestroySpace`,
`GetSpace`, `ResolveSpec`, `EnsureRuntime`, `ReleaseRuntime`). Fake at
`contracts/spawn/v1/fake.go`.
The controller requests workspace and pinned skill mounts from tool-hub
through `PrepareWorkspace` and `PrepareSkillWorker`.
[Mount checks](internal/svc/workspace_test.go).

Tool-hub claims a worker through `ClaimWorker` and changes its lease
through `WorkerLease`. Cellinit serves the direct command call on its
fixed loopback port using a transferred TCP socket.
[Worker lifecycle scenario](../../test/e2e/lifecycle/worker_test.go).

## Does not do

No jobs, no model calls, no identity issuance. Never hands the Docker
socket or a database route to a space-zone container; never starts a
container without an `intents` row committed first
([`TestRuntimeIntent`](../../test/e2e/lifecycle/e2e_test.go),
`adr.spawn-runtime.intent-first`).

## Machines

Runtime: `absent -> starting -> warm -> busy -> draining -> absent`
plus `failed`, `quarantined`, `missing` (`LongLived`). `warm` carries a
15-minute idle TTL, `busy` re-arms through work, `draining` waits for
runs to settle. Sweeper and watchdog run in-process.

Worker generations start under a committed intent, move through
renewable leases and idle expiry, and stop through one Inspect rule.
An unconfirmed stop quarantines the key and keeps its socket directory
assigned. The janitor checks ownership labels for unregistered workers.
[Quarantine test](internal/svc/worker_db_test.go).
[Orphan scenario](../../test/e2e/lifecycle/orphan_worker_test.go).

## Config

`HHUB_SUB`, `HHUB_DSN`, `HHUB_KEYS`, `HHUB_RUNTIME_IMAGE`,
`HHUB_DOCKER_SOCK`, `HHUB_ENDPOINTS`, `HHUB_WORKER_POLICY`,
`HHUB_STORAGE`, `HHUB_SKILL_PROJECTIONS`, `HHUB_NETWORK`; loaded once in
`internal/config`. The policy file is rendered by `keydist` from the
single worker entry in the deployment descriptor. The descriptor supplies
`HHUB_STORAGE` as the render and workspace `volume:path` pairs in that order.
The controller attaches authorized workspace and skill subpaths directly
to runtimes and workers. `HHUB_SKILL_PROJECTIONS` names the projection
volume for these child mounts.

To approve offline executors, give `keydist` an operator-reviewed YAML
profile map with `--worker-recipes FILE` alongside its normal installation
arguments. Restart spawn-controller and tool-hub to load the same policy.
Select the profile name in the space's tools passport and grant its
declared capabilities. The controller resolves the approved image digest
at startup. Claims use its installed content ID. CLI credentials are
installation secrets with the `cli-` prefix. Each delivery is bound to one
worker call. [Example profiles](../../test/fixtures/worker-recipes.yaml),
[image activation test](internal/backend/oci_test.go) and
[credential delivery test](../../test/e2e/channel/oci_test.go).

## Runbook

Starts with `just stack`; needs the Docker socket. Healthy = `/healthz`
with a fresh watchdog age. An existing render-volume workspace requires
a completed transfer before mounting a runtime or worker
([TestWorkspacePrepareRequiresPublishedTransfer](../tool-hub/internal/svc/workspace_ops_test.go#TestWorkspacePrepareRequiresPublishedTransfer)).
If `EnsureRuntime` never reports `ready`,
inspect `fsm.machines` for a runtime wedged in `starting` and the
container logs of `hhub-rt-*`; check `intents` for the last action.
`hubctl user runtime-drain <owner> <space>` requests removal without
deleting the space ([TestHubctlUnblocksJobAndRuntime](../../test/e2e/lifecycle/wedge_unblock_test.go)).
Docker inspect, removal and orphan scans are confined to this installation's
network ([TestDockerRefusesForeignNetwork](internal/backend/docker_test.go)).
