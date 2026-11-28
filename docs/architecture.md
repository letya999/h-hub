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
| tool-hub | agent | postgres | tool admission, owner requests, terminal sessions, skills registry |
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

## How services talk

- HTTP contracts with a service token, a timeout and an idempotency
  key. Undeclared operations are refused (`TestServiceEdge`); forged
  tokens are refused (`TestForgedToken`).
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
compose `test` profile rather than the host engine. Its render-volume
mount path is declared on the volume and delivered as `HHUB_RENDER_DIR`;
restore uses the same declaration rather than a second path. Runtimes launch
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
