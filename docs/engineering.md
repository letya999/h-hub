# Engineering approach

The binding rules are in `AGENTS.md`; this document is the workflow
and the reasoning behind them. Where the two disagree, `AGENTS.md`
wins and this file is wrong.

## Phases

- Work happens inside the current phase brief (`docs/phases/`). The
  brief names acceptance checks; out-of-scope findings go to the phase
  report, not into code.
- A phase closes when its readiness criteria are green in CI, merged
  to `main` and tagged — not when the code is written. Phase N ships
  `v0.0.N`; the index is `docs/phases/plan.md`.
- One thin end-to-end path first (message -> answer with e2e); width
  only on top of a green core.
- Readiness criteria name an external dependency by image, version and
  digest — never by observed behavior alone. A stub passes a
  behavioral criterion exactly as well as the real component; that is
  how the pre-Hermes gap survived eight phases (see the renumbering
  note in `docs/phases/plan.md`).

## One command

`just check` is every gate, identical locally and in CI (rule 23). On
Windows it only starts the pinned `hhub-dev` container — sources
mounted read-only, caches in Docker volumes, pwsh never Git Bash.
Inside Linux it runs the gates directly. `just check-fast` is the
pre-commit subset. A green local run is required before a commit.

The gates: `go build`, `golangci-lint` (thresholds live in
`.golangci.yml`), `go vet`, the trace check, `gitleaks` over history,
the descriptor check, and the Go gate suite in `tools/gates` —
capabilities, docs, env, file scan, git gates, invariants, migration
lint, passport, test hygiene, workflows. Every gate is proven by a
minimal broken example under `testdata/broken/`; the meta-test proves
the thresholds are actually enabled.

## When a gate goes red

Every gate is built to fail on a known-broken input, so a red gate
means the code, not the gate. Fix the root cause in the owning
component, not a guard per caller. Lowering a threshold, adding a
baseline exception or changing an acceptance scenario is an owner-only
change in its own commit (CODEOWNERS) — never a side fix inside
feature work.

## Changes

- One logical change per commit; Conventional Commits in English; no
  AI attribution.
- A new path deletes the old path in the same change (rule 15).
- A bug fix ships with the test that failed before the fix (rule 21);
  the commit-msg hook enforces it for `fix` commits.
- Migrations only expand the schema and stay readable by the previous
  release; drop and rename happen one release later; no down
  migrations (rule 30).

## Decisions

One decision is one ADR in `adr/` — date-slug name, about 60 lines:
context, decision, rejected options, critical invariants with proof
level. There is no "proposed" status; only the owner accepts, and a
service ADR stays a draft in its PR until the service phase (rule 28).
The template is `docs/templates/adr.md`.

## Tests

Tests check behavior at a boundary — contract, state machine, rights
decision (rule 20). They are parallel, without `time.Sleep`, without
environment dependencies, without `t.Skip`. Coverage percentage is not
a goal (rule 22). What counts as evidence, and what nobody must
assume proven, is in `docs/validation.md`.

## Platform

The workstation is Windows; everything that runs is Linux (rule 26).
No `*_windows.go`, no `.ps1`, no platform-specific test skips. Hermes
upstream is not patched; a rare exception ships with an upstream issue
and PR (rule 27).
