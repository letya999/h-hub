# h-hub

h-hub is a security, control and reliability layer for AI assistants.
Hermes owns the agent loop. The first channel is Telegram, on one Linux
host with Docker, Postgres and ru/en.

## Start here

- [Ownership](docs/ownership.md) names the owner, boundary and status of each concept.
- [Vision](docs/vision.md) defines product scope. [ADRs](adr/) record architectural decisions.
- [Pitfalls](docs/pitfalls.md) pairs operating rules with the checks that hold them.
- [Proof](docs/proof.md) records invariants and executed evidence.

## Changes and evidence

- Maintain one ADR per topic. Add dated owner decisions to that ADR in a
  separate commit with an Owner-Decision trailer. Keep plans in the
  conversation and release evidence with the reviewed revision.
- Update ownership, proof and passports where their subjects change.
  Settle the owner of a table, volume, operation, service or concept before
  implementing it.
- Record scope, removed paths, named tests, passing checks on the reviewed
  revision and owner-approved deferrals. Pin real external dependencies by
  image digest or name the tested server. Resolve blocking findings and tag
  releases from the reviewed revision after green CI and reviewer PASS.
- Run live model, registry and credentialed integration checks on dispatch
  and nightly. Live-user and elapsed-time acceptance is required for v0.1.0.

Owner decisions are required to widen vision, reschedule evidence, change
acceptance criteria, weaken a gate or add a module. Record each decision in
its own commit. Keep invariant IDs stable. Policy paths are ADRs, AGENTS.md,
vision, justfile, linters, hooks, CODEOWNERS, CI and tools/gates and tools/archtest.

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

- A change plan names removals and merged paths before additions.
- A ceiling is met by deleting code, not by splitting it.
- A new mechanism's ADR says why the existing primitive cannot do it.
- Each stage reports the line-budget delta it leaves behind.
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
- Preserve the supported migration path. Follow the [store ADR](adr/2026-11-22-store.md)
  for compatibility policy.
- Use one writer per checkout at a time and a short-lived branch. Use English
  Conventional Commits, one logical change per commit.
- The pre-commit hook checks the staged snapshot. Run `just fast` before
  push and `just e2e <group>` for affected acceptance. CI runs on each push.
  Use `just images` to build the pinned stack and
  `just up`, `just down` or `just dev <svc>` to operate it.
- Keep Hermes upstream unpatched. A necessary exception ships with an
  upstream issue and PR. Borrow code only per [the borrowing ADR](adr/2026-12-05-code-borrowing.md).

## Local Docker

- Reuse the existing local Compose project and its caches. Target the services
  the selected check needs. Stateful tests use a test installation, never an
  installation with user data.
- Run `just e2e <group>` on the already-running test installation. Launch,
  rebuild or reconfigure that installation only as a separate operation.
  Add per-run fixtures only for the group that needs them, with memory and
  process limits, no restart policy, and cleanup of their containers and mounts.
- A new local Compose project requires an isolation check that cannot run on
  the shared test stack, such as recovery onto fresh resources. Before startup,
  record why reuse is unsafe, identify the resources and plan their cleanup.
  Remove the run's temporary resources on success, failure or cancellation.
- Reuse published images by digest. Rebuild only affected targets. Retain the
  active local images and any explicitly needed rollback images. Remove
  superseded test images created by the run once they have no consumers.
- Check host free space and the Docker disk budget before heavy local work.
  Check what is running before starting fixtures and verify teardown on exit.
  On Windows, invoke Docker from PowerShell. Keep the source mount read-only
  and build caches in shared named volumes.
