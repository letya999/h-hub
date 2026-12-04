# Collect one SSH key per user through connector intake

Status: accepted (owner decision, 2026-12-03). Evidence in the [proof register](../docs/proof.md).

Credential-broker receives the private key through the paired connector form and owns its binding. Bind the key to the owner, space, approved recipe and SSH peer. Only egress leases it for a current authorized call. The client pins the host key from the reviewed recipe. A missing or foreign key refuses the call. Invariant `adr.ssh-connector-key.scoped-lease`.
