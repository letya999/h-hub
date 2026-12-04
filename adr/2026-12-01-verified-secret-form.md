# Bind credential forms to one approved request
Status: accepted. [First-party intake](2026-12-03-credential-intake.md) defines the form surface.

Channel-hub sends the browser confirmation into the linked private chat and accepts the answer only from that user. Credential-broker binds pairing to user, space, connector, recipe and operation. Consume pairing, seal input and queue verification atomically. Lease the pending version only for the probe and publish under current rights after verification. Replays return the recorded outcome. Tool-hub gets an opaque reference and chat gets status.

Public deployments terminate TLS 1.3 at the reviewed HTTPS proxy, send HSTS and keep request bodies out of proxy logs. HPKE keeps credential values sealed at a passive TLS terminator and while ingress handles the envelope. The installation trusts the exact form origin and the code it serves. An origin serving hostile JavaScript can read input before encryption.

Single-host development can use an approval-bound expiring fragment ticket on the configured loopback origin. Invariants `adr.verified-secret-form.single-use-binding` and `adr.verified-secret-form.canary-isolation` in the [proof register](../docs/proof.md).
