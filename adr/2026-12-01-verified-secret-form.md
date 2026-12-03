# Bind credential forms to one approved request

Status: accepted. [First-party intake](2026-12-03-credential-intake.md) defines the form surface.

Channel-hub verifies the linked user before sending a public pairing code. Credential-broker binds pairing to user, space, connector, recipe and operation. Consume pairing, seal input and queue verification atomically. Lease the pending version only for the probe and publish under current rights after verification. Replays return the recorded outcome. Tool-hub gets an opaque reference and chat gets status.

Single-host development can use an approval-bound expiring fragment ticket on the configured loopback origin. Invariant `adr.verified-secret-form.single-use-binding`.
