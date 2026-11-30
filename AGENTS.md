# h-hub

h-hub is a security, control and reliability layer for AI assistants.
Hermes owns the agent loop. The first channel is Telegram, on one Linux
host with Docker, Postgres and ru/en.

## Start here

- [Ownership](docs/ownership.md) names the owner, boundary and status of each concept.
- [Vision](docs/vision.md) defines product scope. [Decisions](docs/decisions.md) records owner decisions.
- [Pitfalls](docs/pitfalls.md) pairs operating rules with the checks that hold them.
- [Proof](docs/proof.md) records invariants and executed evidence. [Phase plan](docs/phases/plan.md) defines the order.
- Read the current brief. Use repository documents as the source of truth.

## Work and close a phase

1. Commit a one-page brief from the [template](docs/phases/template-brief.md)
   before implementation. Name owners, readiness tests and their CI groups,
   real external dependencies by image digest or server, and paths to retire.
2. Work within the brief. Update ownership, proof and passports where their
   subjects change. A table, volume, operation, service or concept without
   an owner requires a decision from the owner before implementation.
3. Open a PR to protected `main`. For every readiness criterion record the
   named test and passing CI job on that revision. A fresh reviewer checks
   the diff against the brief, ownership and pitfalls. Resolve blocking
   findings, merge after green CI and reviewer PASS, then tag the release.
4. Keep the phase report in the PR. Record scope, evidence, removed paths
   and owner-approved deferrals. Time and live-user acceptance belongs to
   phase 21. Phase speed is limited by evidence.

Owner decisions are required to widen vision, reschedule evidence, change
acceptance criteria, weaken a gate or add a module. Record each decision in
its own commit. Keep invariant IDs stable.

## Boundaries

- Each service owns its binary, contract, database or volume, and machines.
  Import contracts, shared infrastructure and the service's own internal code.
- Service calls use an authorized descriptor edge, token, timeout and
  idempotency key. Space-zone services have no database access. The ownership
  map names the worker socket and watchdog read-only exceptions.
- Spawn-controller owns the Docker socket. Harness-runtime owns Hermes formats.
  Tool-hub owns tool admission. Content remains at its named owner.
- `hubctl` is a thin client. Only `cmd/hubctl/install` opens Postgres.
- Rights come from unconditional grants in one effective passport digest.
  The agent cannot inspect or edit its own grants.
- Each durable transition uses `fsm.Transition` and records effects in its
  transaction. Non-final states name a deadline and next actor, except
  explicitly long-lived states. Uncertain effects require a decision.

## Code and verification

- Limits are 60 lines per function, 500 per file, 20 methods or fields per
  type and five parameters. A service declares up to ten `HHUB_*` variables
  in one config package and passes typed config to callers.
- Handle every error. Missing input is refused. Retire a replaced path in
  the same change. Use the en and ru catalogs for user-visible strings.
- Each capability, toolset and tool has a mock-channel e2e with a scripted
  model and real containers. Tests assert behavior on a boundary, run in
  parallel, and use deadline-based waits. A bug fix includes a regression test.
- Keep `//nolint` specific and explained. Keep secrets and generated artifacts
  out of Git. Keep local tools and tests Linux inside pinned `hhub-dev`.
- Preserve the current migration path until its phase changes it. The
  [pre-0.1.0 decision](docs/decisions.md) governs S3 and S4 cleanup.
- Use one checkout and one short `phase/<ID>` branch. Use English
  Conventional Commits, one logical change per commit.
- Current local commands are `just check-fast`, `just check` and `just up/down`.
  S3 introduces `just fast`, `just e2e <group>`, `just dev <svc>` and `just images`.
  Until S3, run the existing local gate set before committing.
- On Windows, invoke Docker from PowerShell. Keep the source mount read-only
  and caches in named volumes. Reuse published images by digest.
- Keep Hermes upstream unpatched. A necessary exception ships with an
  upstream issue and PR. Build h-hub code from scratch.
