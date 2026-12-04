# Make keyring effects replay-safe and auditable

Status: accepted (owner decision, 2026-12-03). Target design. Evidence in the [proof register](../docs/proof.md).

Credential-broker defines durable transitions for paired form submission, verification, version publication, rotation and binding revocation using [the shared FSM](2026-11-22-fsm.md). The owner acts while a form is open. Tool-hub records verification while it is pending. Broker expires either state at its deadline and erases the intake material. Keep the existing OAuth exchange and refresh lifecycle. A transition records its actor, deadline and effects with the durable intent. A verified new version replaces the active pointer atomically. Keychain calls reconcile a stable operation and item ID after a crash. Unobservable upstream outcomes remain uncertain until resolved.

Only `confirmed` authorizes publication in v0.1. The reviewed operation must prove the account and permission required by the recipe. Credential acceptance or an anonymous success cannot substitute for that proof. An anonymous recipe has no credential publication. Following [audit ownership](2026-11-27-audit-events.md), audit issuance before delivery and refuse issuance if the write fails. Egress records observations separately and preserves uncertainty. Record actor, binding, version, recipient, operation and structured outcome. Retain replay evidence until settlement. Local revocation closes issuance immediately. Upstream revocation requires provider evidence.

Invariant `adr.credential-lifecycle.auditable-replay`. See the [proof register](../docs/proof.md).
