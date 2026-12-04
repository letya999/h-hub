# Bind credential forms to one approved request
Status: accepted. [First-party intake](2026-12-03-credential-intake.md) defines the form surface.

Channel-hub sends the browser confirmation into the linked private chat and accepts the answer only from that user. Credential-broker binds pairing to user, space, connector, recipe and operation. Consume pairing, seal input and queue verification atomically. Lease the pending version only for the probe and publish under current rights after verification. Replays return the recorded outcome. Tool-hub gets an opaque reference and chat gets status.

Single-host development can use an approval-bound expiring fragment ticket on the configured loopback origin. Invariant `adr.verified-secret-form.single-use-binding`. Invariant `adr.verified-secret-form.canary-isolation` covers synthetic credentials across the browser, the reviewed peer and the observable model, storage, logging and execution boundaries.
