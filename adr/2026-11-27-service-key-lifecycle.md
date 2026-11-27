# Bootstrap service identity with proof of possession

Records the shipped issuance path. Rotation and revocation procedures await owner review.

## Context

Restoring an installation must preserve the ability to authenticate a service without exposing the identity issuer's private key to runtime containers.

## Decision

`hubctl init` provisions installation keys. Keydist materializes the service's own private key, verification keys and the operation edge table in service-scoped mounts. Identity-hub imports the sealed issuer bootstrap into its database, verifies correspondence with the configured public key and consumes the bootstrap. The space runtime uses an admitted run token. It requires no service signing key.

A caller proves possession of its Ed25519 key over the service, audience and nonce. The HTTP issuance verifier checks the proof. Identity-hub claims the nonce durably and mints a short-lived purpose-bound token (currently 15 minutes). Receivers check the signature, audience and permitted operation. A valid signature is insufficient for a missing edge.

The current proof carries no signed issue time or expiry. The nonce store expires its replay record. Define a freshness window for proofs as well as for bearer tokens before declaring bootstrap replay resistance across that boundary. For rotation require a known cutover, new-key verification, an explicit bound on old tokens, and recovery when a consumer missed distribution. For emergency revocation define how to stop new issues and when already-issued tokens cease working. Those operational guarantees still lack a demonstrated end-to-end lifecycle.

## Rejected

Distributing a common private signing key would let one service impersonate every other one. Equating token expiry with key revocation would leave the compromised issuer path open.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.service-key-lifecycle.proof-freshness` — An old issuance proof must remain unusable after its original nonce record has aged out.

[Distribution](../cmd/keydist/main.go), [issuer import](../services/identity-hub/internal/svc/issuer.go), [HTTP authentication](../services/identity-hub/internal/svc/svc.go), [proof](../contracts/identity/v1/issuer.go), [nonce retention](../services/identity-hub/internal/svc/nonces.go), [service-edge decision](2026-11-23-service-edges.md).
