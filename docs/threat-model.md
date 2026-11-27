# Threat model

Scope: what the built system defends today. Open claims are not
listed in prose here — every `deferred` row in `docs/invariants.md` is
a boundary nobody must assume holding; the current concentration is
phase 14c (terminal hardening, freeze/reclaim admission, workspace
durability across restore, consistent-release recovery, nonce proof
freshness).

## Trust boundaries

Six zones with declared edges (`deploy/descriptor.yaml`); the compose
file is generated from it:

- **edge** — channel-hub faces the outside world through the channel
  API. Intake is untrusted.
- **control** — identity-hub, task-engine, spawn-controller: the
  trusted core owning identity, work and containers.
- **agent** — tool-hub mediates every tool effect.
- **egress** — model-gateway is the only exit to model providers.
- **secret** — credential-broker holds secrets on its own SQLCipher
  volume.
- **space** — harness-runtime and workers execute model-decided
  actions. They have no route to any database and no database
  credentials (`TestSpaceNoDB`).

## Assets and their invariants

**Secrets.** Sealed at rest with purpose-bound encryption; a wrong
purpose or key id fails to open (`TestWrongPurposeOrKidFails`). Secret
values must not appear in volume dumps, service logs, inspect output
or answers (`TestSecretsAbsentFromDumpLogsInspectAndAnswer`). Model
route credentials exist only as broker leases — a value in env, spec
or files, or an unknown ref, is refused
(`TestRouteKeyLeasesFromBroker`).

**Tenant isolation.** One owner must not read another owner's outbox
(`TestMockChannelThreeUsers`). An operator acting as a foreign owner
is refused (`TestActAsBindsAndAudits`).

**Service identity.** Every inter-service call carries a service
token. Forged tokens are refused (`TestForgedToken`); operations
without a declared edge are refused (`TestServiceEdge`); a model call
without a valid run token is refused (`TestForgedRunTokenRefused`).

**The model is data, never authority.** Every tool effect passes
tool-hub admission against the current grants digest; a call without
the grant is refused and never reaches an executor
(`TestCapabilityTriples`). Content the model reads or writes —
messages, web pages, tool output — carries no authority.

**Pinned supply chain.** Images launch by digest: a tag without a
digest or a substituted digest is refused before launch
(`TestHermesPinnedProcess`). Runtime creation with a changed image is
refused (`TestSpecDigestBindsImage`). The Hermes pin is verified
against the official release before the stack builds.

**Spend ceilings.** Parallel reservations cannot overflow the ceiling
(`TestParallelReservesCannotOverflow`); a settle without a matching
reservation is refused (`TestEstimateChargedWhenUnmeasured`).

**Owner-request integrity.** A second answer to an answered request is
refused (`TestOwnerAnswerSingleUse`); approval is bound to the human —
a run token answering its own request is refused
(`TestOwnerRequestSelfAnswer`).

## Deny-path discipline

Absence of evidence is a deny, not a warning. Missing input is a
refusal, not a quiet mode: a missing database refuses startup
(`TestStoreMissingDatabaseRefusesStartup`). Killed work is `uncertain`
and refuses blind retry (`TestKillUncertain`); a late receipt does not
reopen settled work (`TestLateReceiptRecordedWithoutReopening`). Every
forbidden path above has a test that must reject it; the register is
`docs/invariants.md`, and the trace gate fails on an invariant without
an executed check.

## Trusted base

The host and the Docker daemon are trusted: the operator owns both.
h-hub defends the boundaries above assuming the host is not hostile;
physical access, daemon compromise and upstream Hermes vulnerabilities
are the operator's domain and upstream's respectively.
