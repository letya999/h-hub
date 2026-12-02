# Apply connector credentials at their approved boundary

Status: accepted (owner decision, 2026-12-03).

This extends the reviewed egress and OCI credential delivery rules. Tool-hub admits the operation and egress-gateway validates the actual recipient, method or operation and route against the reviewed binding. An isolated OCI worker receives a placeholder or bridge address. The real material travels from the broker to the declared egress operation and reaches the approved peer. Egress exposes reviewed response fields and sanitized errors, dropping reflected material or refusing the response if safe projection is unavailable.

An explicitly authorized executor may receive only the required material through its declared channel, such as an FD, short-lived file or helper. mTLS and request signing run at the approved boundary. Non-exportable keys stay with the configured signer, which signs only requests authorized for that binding. An unsupported delivery requirement stops admission before asking for a secret.

Invariant `adr.credential-application.approved-recipient`. See the [proof register](../docs/proof.md).
