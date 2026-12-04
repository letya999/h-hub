# service-edges: token auth on declared descriptor edges only

Status: accepted (owner decision, 2026-11-23).

## Context

Calls without a declared identity create ambient trust between components.

## Decision

Every inter-service call carries an Ed25519 service token. The caller proves its key to identity-hub (`IssueServiceToken`) and receives a token scoped to `(sub, aud)`. The callee verifies the signature and the operation against the edges from `deploy/descriptor.yaml`, which keydist renders into each service's keys volume.

For `ActAs`, identity-hub verifies the operator's signed delegation request, checks owner, space and target, audits the operation and issues a scoped owner token. Operator operations verify that token and its declared edge.

## Rejected

- A shared internal token header trusted on arrival: the verifier is
  then a config file anyone can edit, and identity comes from headers —
  banned by rule 9.
- Installation-wide mTLS. The [credential-edge decision](2026-12-03-credential-peer-tls.md) narrows it to credential-sensitive operations and retains descriptor checks.

## Invariants

- adr.service-edges.forged-rejected — `TestForgedToken` (e2e)
- adr.service-edges.edge-required — `TestServiceEdgeMatrix` (e2e)
- adr.service-edges.rendered-table — `TestRenderEdges` (keydist)
- adr.service-edges.operator-audited — `TestActAsBindsAndAudits` (DB)
