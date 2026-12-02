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

The operator, host and Docker daemon are trusted. Physical access, host or daemon compromise and vulnerabilities in the pinned upstream assistant are outside these isolation guarantees. The [intake target](../adr/2026-12-03-credential-intake.md) trusts page delivery and authentication of the broker key.
