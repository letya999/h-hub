# Validate the three parts of connector credential access

Status: accepted (owner decisions D1–D3). Evidence `adr.credential-application.typed-access` in [proof](../docs/proof.md).

The access contract validates destination, application and verification independently and checks their compatibility before issuing a lease. Remote MCP pins its endpoint. HTTP read and Git pin the origin and routes. SSH and trusted CLI derive their access plan from the reviewed command. The binding pins the same scope and credential fields at intake and use.

Header, Basic, TLS client authentication, request signatures and trusted files name the fields applied by Egress. SSH uses the pinned peer, user and declared key. OAuth supplies a bearer credential through the same HTTP application after profile and binding validation. HTTP verification requires an approved protected read with account and permission evidence. A reviewed SSH or trusted CLI operation may use a zero exit code as proof when that operation tests access under the selected credential.

Broker settlement records the observed outcome and ends the connector lease in one transaction. A timed-out lease, revoked binding and provider-confirmed revocation retain separate meanings.
