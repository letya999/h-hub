# Own remote MCP OAuth in credential-broker

Status: accepted. [Credential lifecycle target](2026-12-03-credential-lifecycle.md). Provider acceptance is tracked separately in the [proof register](../docs/proof.md).

Tool-hub approves the exact MCP resource, issuer and scopes. Egress owns bounded metadata discovery and denies other peers. Broker owns registration, S256 PKCE, exchange and refresh, binding one-use expiring state to connection, owner and callback. Channel-hub delivers the link to the originating chat. Ingress forwards proof and callback, and the broker verifies pairing before redirecting.

Broker encrypts tokens and claims one refresh per version. A refused or uncertain grant requires fresh consent and its material is retired. Only egress leases an unexpired token for the approved endpoint. Invariant `adr.remote-mcp-oauth.approved-peer`.
