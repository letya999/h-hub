# Make keyring effects replay-safe and auditable

Status: accepted (owner decision, 2026-12-03). Target design. Evidence in the [proof register](../docs/proof.md).

Credential-broker defines durable transitions for paired form submission, verification, version publication, rotation and binding revocation using [the shared FSM](2026-11-22-fsm.md). The owner acts while a form is open. Tool-hub records verification while it is pending. Broker expires either state at its deadline and erases the intake material. Keep the existing OAuth exchange and refresh lifecycle. A transition records its actor, deadline and effects with the durable intent. A verified new version replaces the active pointer atomically. Keychain calls reconcile a stable operation and item ID after a crash. Unobservable upstream outcomes remain uncertain until resolved.

Following [audit ownership](2026-11-27-audit-events.md), record authorized issuance before delivering material and refuse issuance when the audit write fails. Egress records observed outcomes separately and preserves uncertainty. Evidence names actor, binding, version, recipient, operation and outcome. Store identifiers and structured outcomes only. Keep open effects and records needed for replay until they settle. Local revocation closes issuance immediately. Upstream revocation succeeds only with provider evidence.

Invariant `adr.credential-lifecycle.auditable-replay`. See the [proof register](../docs/proof.md).
