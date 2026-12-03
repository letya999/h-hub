# Require authenticated TLS on credential service edges

Status: accepted (owner decision, 2026-12-03). Invariant `adr.credential-peer-tls.peer-identity` in the [proof register](../docs/proof.md).

Keydist provisions installation-scoped TLS identities for ingress, tool-hub, credential-broker and egress. It derives separate TLS signing keys from the installation's existing private keys. The operator's TLS authority certifies exact service identities. Peer certificates are independent of provider credentials. Regenerate the leaf certificates with keydist and restart participating services before expiry.

Credential operations on credential-broker and egress and the Broker-to-ToolHub form progress edge accept TLS 1.3 on port 9443. Each request still carries a scoped service token and must pass the descriptor edge. The certificate identity must match the token subject. Clients pin the service name and refuse transport changes. The plain listener continues to serve noncredential operations and health probes. A restored installation regenerates its peer identities from restored installation configuration.
