# Resolve people through verified links and bound delegation

Records the current identity model. Owner review pending on deactivation for work already in flight.

## Context

Several equal people share one installation. A provider username or arbitrary request header cannot authorize access to a home space.

## Decision

Identity-hub owns each human principal, its active/disabled machine, home space and verified `(channel, external ID)` links. Operators provision people. Linking consumes a time-limited single-use code through the channel contract. Resolution and issuance for a link require the active binding. Agent grants are evaluated separately against the space passports.

`ActAs` is local operator delegation. The incoming operator proof already names owner, space and target audience. All must match the requested token. The returned token identifies the operator acting for that scope, and identity-hub records the delegation. The principal's normal channel path uses its verified link. A link is not proof of operator authority. ActAs can be needed for provisioning before normal channel access exists.

Deactivation refuses subsequent resolution. An already issued bearer or dispatched run has a separate lifetime and downstream verification path. Define an explicit stop/expiry policy for these and in-flight approvals before promising immediate global revocation. Keep operator recovery explicit and auditable.

## Rejected

A full human RBAC or a general-purpose identity provider would change the product's scope. Treating a presented user ID as authority would lose the channel binding.

## Invariants

Acceptance is deferred to phase 21. See the [proof register](../docs/invariants.md).

- `adr.principal-scope.disabled-inflight` — Disabling a principal must yield the documented disposition for a previously issued token, dispatched run and pending approval.

[Principal lifecycle](../services/identity-hub/internal/svc/people.go), [links](../services/identity-hub/internal/svc/links.go), [ActAs binding](../services/identity-hub/internal/svc/svc.go), [link lifecycle test](../services/identity-hub/internal/svc/people_db_test.go#TestPrincipalLinkLifecycle), [operator scope test](../services/identity-hub/internal/svc/act_as_db_test.go#TestActAsBindsAndAudits).
