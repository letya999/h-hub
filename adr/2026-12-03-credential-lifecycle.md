# Connector credential versions and verification

## Context

Credential-broker owns staged and active versions, accounts, bindings,
issuance, rotation and revocation. Egress and workers observe the reviewed
peer response. Tool-hub uses the broker's recorded evidence and current
review to decide activation.

## Decision

Bind each attempt to the recipe digest, owner, account variant and credential
recipient. For `secret_fields`, perform the approved operation with the staged
credential and a control call without it. Require success with the credential
and a credential-sensitive refusal without it. A timeout or transport error
leaves the outcome uncertain. For `oauth2`, perform the reviewed read after
the code exchange. A verified account identifier can establish account
evidence. A device session must prove the reviewed account and operation.
For `config_only`, use inventory and the approved read without publishing a
credential version.

Record the highest proved rung of `authenticated`, `account` or `confirmed`.
`authenticated` proves credential-sensitive access. `account` also binds the
provider account. `confirmed` proves the reviewed permission where one was
specified. Display and audit the rung actually reached.

A durable transition records the intent, observation and actor. Publish a new
version by atomically replacing the active pointer. Preserve the active
version during failed or uncertain rotation. Reconcile keychain effects by
stable operation and item identity. Unobservable effects require a decision
to retry a safe check or discard the draft. An uncertain OAuth code exchange
requires fresh sign-in. Local revocation closes issuance immediately and
invalidates the binding. Record recipient, operation and observed outcome
before returning or retrying credentialed use.

## Owner decisions

On 2026-12-07 the owner retained one selected credential account per
connector binding. Multiple simultaneous credentials return after their
binding and authorization semantics are reviewed. Provider-side token
revocation returns when a reviewed provider operation can verify the outcome.

## Invariants

Owns invariant `adr.credential-lifecycle.auditable-replay`.
Owns transferred invariant `adr.credential-verdict.awaiting-decision`.
Owns transferred invariant `adr.credential-verdict.typed-result`.
Owns transferred invariant `adr.verification-ladder.graded-proof`.
Owns transferred invariant `adr.connector-credential-accounts.independent-binding`.

## Rejected

Treating anonymous success as proof of a credential, publishing on an
uncertain outcome, replacing the active version before verification, and
equating local revocation with provider-confirmed revocation.
