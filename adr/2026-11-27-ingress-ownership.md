# Route ingress to the owner of the form or webhook

Phase 19 design draft. Production routes, pairing and webhook acceptance remain future work.

## Context

A public URL is transport, while a browser user, a verified channel identity and an external webhook signer have different proofs of authority.

## Decision

Ingress-gateway terminates the declared public route, enforces method and size limits and forwards to the registered owner. It stores no credential values, form state or workflow events. Public origins come from installation configuration. Allocate one-time form nonce and expiry in credential-broker. Pair the form with the verified chat recipient by comparing the code there. A link alone cannot authorize secret entry or change the recipient. The broker keeps secret material, form state and versioned bindings, while tool-hub owns the associated owner request. Close or expire both sides and reconcile a one-sided pair after restart.

For a webhook, its listener's owner verifies signature and freshness, deduplicates a stable delivery identity and persists the event before acknowledging acceptance. Forwarding may succeed while the owner's transaction fails. Return a retryable failure in that case. Delivery and later automation remain the consumer's responsibility. Explicitly decide which listener can accept a webhook before proactive-engine ships in phase 20.

Entry criteria: wrong peer, replayed/expired form nonce, wrong signature and oversized body are all refused; secret bytes do not enter chat, logs or ordinary audit; duplicate delivery after restart creates one event.

## Rejected

A gateway-owned secret store or event queue would duplicate credential-broker or the listener. Letting a URL act as a bearer approval would discard verified channel pairing.

## Invariants

Acceptance is deferred to phase 19. See the [proof register](../docs/invariants.md).

- `adr.ingress-ownership.paired-form` — A public form URL without the matched, unexpired verified-channel pairing must not authorize a secret write.

[Phase ordering](../docs/phases/plan.md), [owner request contract](../contracts/ownerreq/v1/types.go), [current operator broker contract](../contracts/cred/v1/types.go). Design basis: h-hub blueprint §§2 and 6.3.
