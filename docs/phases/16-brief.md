# Phase 16 · Recipes and connectors

Release `v0.0.16` follows the accepted `v0.0.15` tag and its green CI.
The implementation starts from the phase 15 MCP and CLI worker contracts
and uses the existing admission and owner request mechanisms.

## Scope

- Expose the versioned operator recipe catalog and search it alongside
  the official MCP Registry and ToolHive registry data. Search returns
  candidates. An operator turns an approved candidate into a recipe with
  `hubctl recipe import <registry>:<name>@<version>`.
- Derive the draft deterministically from the requested version's
  structured registry record. Each recipe declares its hosts and secret
  fields. The phase 16 registry fixtures use reference server records.
- Use the onboarding skill and `/connectors` to discover and manage a
  connector. Tool-hub owns onboarding, the probe, the single active slot
  per target within its owner scope, and the tool projection. It uses
  the existing grants for admission. Credential-broker owns operator
  secret values. Connector execution is limited to local targets.
- Use one onboarding state machine and one pending approval gate per
  onboarding. A successful probe precedes activation. Journal entries
  record progress and support safe retries.
- On approved deletion, revoke admission and remove the tool projection
  before cleanup. Finalizers release connector-owned resources
  idempotently. Verify each resource kind with its owner and persist a
  zero-remaining receipt before completing deletion. An unavailable
  owner or an ambiguous absence leaves cleanup incomplete.

Remote connector execution belongs to phase 18. User secrets and OAuth
belong to phase 19.

## Readiness

- Through the mock channel and scripted model, find a recipe, onboard
  it through the skill, approve the request, pass the probe, list the
  connector with `/connectors`, and invoke its local target through the
  phase 15 worker path. Verify that credential-broker supplies the
  operator secret and that recipe data and user-visible output omit it.
- Find candidates in the operator catalog and both pinned registry
  sources. A registry candidate cannot be used before operator
  approval. As an operator, import recipes for the pinned reference
  servers and verify hosts and secret fields against their records.
  Repeated draft generation yields the same recipe without hand edits.
- Attempt to occupy the same active slot twice and observe a refusal.
  Fail a probe and verify that the target has no active listing or tool
  projection and that a new onboarding attempt can claim its slot.
- Remove the live connector and verify that calls are denied, all
  connector-owned resources are absent, and the zero-remaining receipt
  is saved. An unverified cleanup stays incomplete and can be retried
  without touching resources owned by other connectors.
- Run `just check` with real local containers, the mock channel, the
  scripted model, and pinned registry fixtures. Pass mandatory CI on
  the reviewed PR revision, merge through protected `main`, and tag
  `v0.0.16`. Record the checked SHA, CI link, release commit, and
  observed result for every readiness criterion in the phase report.
