# Threat model

This describes built boundaries. [Ownership](ownership.md) names decision owners. [Proof](proof.md) records allowed and denied paths, reviewed evidence and pending checks. Accepted target ADRs describe future boundaries.

## Trust boundaries

The deployment descriptor defines endpoints, mounts and allowed service operations for six zones.

- **Edge.** Channel-hub normalizes untrusted input. Ingress serves forms and forwards proofs. Credential-broker verifies the paired submission.
- **Control.** Identity-hub authenticates principals. Task-engine owns durable work. Spawn-controller owns Docker lifecycle authority.
- **Agent.** Tool-hub checks live passport grants and admits each effect. Model and tool text carry no approval authority.
- **Egress.** Model-gateway owns model traffic, quota reservation and accounting. Egress-gateway checks the reviewed tool peer.
- **Secret.** Credential-broker owns SQLCipher, sealed values and scoped leases. A purpose-bound blob opens only under the correct purpose and key. Broker material stays outside model inputs, answers, logs, volume dumps and inspect output.
- **Space.** Harness-runtime and workers execute admitted operations without database routes or credentials. Hermes runs at a verified pin with a checked inventory.

## Deny paths

Service tokens authenticate the caller. Descriptor edges constrain operations. A forged token, missing edge or mismatched run is refused. Tenant scope follows verified identity. An operator cannot act as a foreign owner. A run cannot answer its own approval. A substituted runtime pin or inventory mismatch prevents readiness. Missing storage refuses startup.

Model reservations respect the configured ceiling. Tool-hub checks current grants on each invocation. A model route credential must be a broker lease. Unknown credential references and out-of-contract tool traffic are refused. An interrupted effect remains uncertain until resolved. A late receipt does not reopen settled work.

## Trust assumptions

The operator, host and Docker daemon are trusted. Physical access, host or daemon compromise and vulnerabilities in the pinned upstream assistant are outside these isolation guarantees. [Verified forms](../adr/2026-12-01-verified-secret-form.md) trust the code delivered by the approved origin and the broker key it serves.

- Secret pasted into chat, browser replay or cross-origin requests follow the [pairing and envelope ADR](../adr/2026-12-01-verified-secret-form.md), exercised by `credentials-canary`.
- Recipient substitution and reflected credentials follow [recipient approval](../adr/2026-12-04-connector-recipient-approval.md) and [typed access](../adr/2026-12-04-typed-connector-access.md), exercised by `TestReviewedCLIReadsGitThroughApprovedPeer` and `TestMockFormBasicAuthCredentialedCall`.
- Wrong-account publication and ambiguous verification follow the [credential verdict ADR](../adr/2026-12-04-credential-verdict.md), exercised by `TestOIDCSubjectMustMatchReviewedPermissionAccount` and `TestUncertainVerificationExpiryDiscardsTheDraft`.
