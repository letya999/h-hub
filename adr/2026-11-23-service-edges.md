# service-edges: token auth on declared descriptor edges only

Status: accepted (owner decision, 2026-11-23).

## Decision

Every inter-service call carries an Ed25519 service token. The caller proves its key to identity-hub
(`IssueServiceToken`) and receives a token scoped to `(sub, aud)`. The callee verifies the signature and
the operation against the edges from `deploy/descriptor.yaml`, which keydist renders into each service's
keys volume.

For `ActAs`, identity-hub verifies the operator's signed delegation request, checks owner, space and
target, audits the operation and issues a scoped owner token. Operator operations verify that token and
its declared edge.

## Rejected

- A shared internal token header trusted on arrival would let editable configuration determine identity.
- Installation-wide mTLS. The [credential-edge decision](2026-12-03-credential-peer-tls.md) narrows it to credential-sensitive operations and retains descriptor checks.

The [proof register](../docs/proof.md) records `adr.service-edges.forged-rejected`, `adr.service-edges.edge-required`, `adr.service-edges.rendered-table` and `adr.service-edges.operator-audited`.
