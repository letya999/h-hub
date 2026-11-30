# h-hub

License: **AGPL-3.0-only**. See [LICENSE](LICENSE) and
[THIRD_PARTY.md](THIRD_PARTY.md).

A security, control and reliability layer over AI assistants —
harness-agnostic, Hermes first. Hermes thinks; h-hub makes execution
safe and reliable for several equal users, initially through Telegram,
on one Linux host with Docker and Postgres.

## Layout

- `deploy/` — descriptor.yaml is the single inventory of services,
  zones, resources and edges; compose.yaml is generated from it.
- `cmd/hubctl` — install, doctor and operator CLI.
- `internal/` — repo-only internals (descriptor model).
- `shared/` — infrastructure packages only: store, fsm, httpapi,
  errors, auth, log, locale, clock, proctree, lifecycle, seal, testkit.
  No domain code, no service imports.
- `contracts/` — wire contracts, clients and fakes.
- `services/` — binaries and internal code by service.
- `tools/` — repository gates, meta-test, proof runner, archtest.
- [docs](docs/ownership.md) — ownership, product vision, decisions, proof,
  passports, threat model, engineering pitfalls and the phase plan.
- [adr/](adr/) — retained architecture decisions.

## Checks

`just fast` runs lint and race tests against a persistent test Postgres.
Targeted e2e run in pinned Linux tooling. GitHub runs the same test groups
in parallel and aggregates them in `ci-ok`.

```powershell
just fast
just images
just e2e connectors
just up
just dev tool-hub
just doctor
just down
```

Set `HHUB_PROJECT` before running local recipes to use a separate stack
and data directory. `just dev` overlays one Compose service for the
current run. `just up` selects the baked images. The backup and restore
recipes operate on the default `hhub` installation.

## Rules

- Atomic English Conventional Commits; no AI attribution.
- One owner per state, rule, mechanism and concept.
- Every gate is proven by a minimal broken example under
  `testdata/broken/`.
- See [AGENTS.md](AGENTS.md) for the enforced contract and [ownership](docs/ownership.md#concepts) for vocabulary.
