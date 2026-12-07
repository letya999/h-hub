# Network and credential delivery for connectors

## Context

Workers run reviewed third-party code. Tool-hub owns call admission.
Egress-gateway enforces destinations, spawn-controller owns workers and the
connector network, and credential-broker owns credential issuance.

## Decision

Tool-hub issues one signed CONNECT lease per admitted call. Egress verifies
its seal, scope, destination and expiry at the proxy boundary. Lease hosts
come from the recipe or approved URL fields that declare egress. CIDR
prefix lengths are at least 20 for IPv4 and 32 for IPv6. Check the actual
peer and port against the signed lease. Private destinations also require
an operator-installed allowlist match. The reviewed account or recipe binds
the same host and port. Local service networks remain isolated.

Spawn-controller attaches only the reviewed connector worker to the
connector network with the authorized proxy endpoint from the descriptor.
Cellinit binds declared loopback forwards for the approved upstream host and
port. Local MCP uses reviewed sockets. Egress binds remote headers, Basic
auth or OAuth to the reviewed origin and delivers SSH credentials within
its SSH adapter. Release credentials and forwarding state with the call.

Broker seals stdio and CLI deliveries to the attested cellinit recipient.
Cellinit opens the envelope for the attested call and applies the reviewed
`delivery[]` to the child environment or private files. The structured
values are always a JSON object. Compare the call and version binding before
opening. Remove temporary files and terminate the leased worker's access
when execution settles. Project bounded observations without credential data.

## Owner decisions

On 2026-12-07 the owner set the lease prefix limits and bound each lease to
one call. Review approval names the exact private destination. The operator
owns private network exceptions.

## Invariants

Owns transferred invariant `adr.tool-egress.reviewed-peer`.
Owns transferred invariant `adr.oci-credential-egress.token-at-peer`.
Owns transferred invariant `adr.credential-application.approved-recipient`.
Owns transferred invariant `adr.credential-application.typed-access`.
Owns transferred invariant `adr.local-mcp-endpoints.exact-socket`.
Owns transferred invariant `adr.connector-egress-proxy.lease-connect`.

## Rejected

Caller-supplied private peer exceptions, unrestricted worker egress,
a reusable lease, and unsealed credential delivery to a worker.
