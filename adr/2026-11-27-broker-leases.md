# Issue short-lived credentials for an explicit consumer

Records the shipped broker model. Scope and audit recovery are open review items.

## Context

SQLCipher and sealing protect stored values. An authorized process still receives real bytes, so the object it may request and the lifetime of the handle are independent decisions.

## Decision

Credential-broker owns versions, skill bindings and audit in its SQLCipher volume. Ordinary `Acquire` resolves a platform reference, reads the current version and records actor, ref and lease. It returns fields only to the service caller. `AcquireSkill` additionally binds owner, space, immutable revision, script, slots and the calling service. A binding to a version retains that version until changed. Operator inputs use the broker contract.

The in-memory lease book binds ID, subject, reference or generation, and a 90-second expiry. Revoke consumes the handle once for that subject. Restart invalidates outstanding handles. A caller that already received the bytes can still hold them. Provider-side invalidation requires credential rotation or a provider mechanism. Generic Acquire checks the operation edge and platform ref form. There is no per-reference service entitlement there comparable to a skill binding.

`Snapshot` creates the encrypted database copy for the backup job. SQLCipher keys and the installation KEK are protected backup material. Current snapshot replacement removes the previous file before `VACUUM INTO`. Review interrupted replacement, concurrent capture and retention of old snapshots across revocation. Expired handles are removed on lookup, so abandoned acquisitions also need bounded cleanup.

## Rejected

Persisting lease fields or treating a lease ID as a reusable general grant increases both disclosure and recovery scope.

## Invariants

Acceptance is deferred to phase 21. See the [proof register](../docs/invariants.md).

- `adr.broker-leases.reference-scope` — A service approved for one installation credential must be refused a different service's credential even when both use the Acquire operation.

[Acquisition, revocation and snapshot](../services/credential-broker/internal/svc/ops.go), [lease book](../services/credential-broker/internal/svc/leases.go), [skill bindings](../services/credential-broker/internal/svc/skills.go), [at-rest decision](2026-11-22-secrets-at-rest.md).
