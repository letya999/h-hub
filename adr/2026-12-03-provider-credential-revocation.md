# Require provider evidence before confirming upstream revocation

Status: accepted (owner decision, 2026-12-03).

The [credential lifecycle](2026-12-03-credential-lifecycle.md) closes local issuance when a binding is revoked. An upstream credential can remain valid independently. Keep lease expiry, local binding revocation and the provider's revocation outcome distinct in audit records.

Defer general execution of provider revocation. Add it when a supported provider has a documented operation and an observable result. Acceptance must cover retry after a lost response and leave an unobservable upstream outcome uncertain. Local revocation continues to close issuance without waiting for the provider.
