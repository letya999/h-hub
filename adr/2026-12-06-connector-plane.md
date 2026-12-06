# Isolate leased connectors on a dedicated network

Accepted (D6 course correction, 2026-12-06). The space network exposes runtime and service endpoints. A dedicated internal `<project>-connectors` network allows only the egress proxy. Spawn-controller owns worker attachment and derives the network name from `HHUB_NETWORK`. The Compose generator attaches egress-gateway as the sole service. The gateway binds its service listeners through the control-only `egress-control` alias.
The existing CONNECT listener on 9080 verifies tool-hub's Ed25519 lease for the reviewed recipe digest, expiry and exact host/port grants. A leading dot matches subdomains. Spawn-controller supplies proxy environment variables and `NODE_USE_ENV_PROXY=1`. Workers without a lease use `NetworkMode: none`. The network policy follows ToolHive through one shared CONNECT listener, with no proxy sidecar or separate DNS.

| Secret visibility | Before | After |
| --- | --- | --- |
| Credential broker | Existing credential store and scoped issuance | Existing credential store and scoped issuance |
| Tool-hub | The delivery code expects plaintext in memory. The broker refuses its connector lease request. | Same |
| Worker slot and child process | Delivery path uses a slot file and the child environment | Same |
| Egress gateway | Scoped remote MCP credential in service memory and signed lease in proxy memory | Same |

| Network reachability | Before | After |
| --- | --- | --- |
| Connector worker with a lease | Space services, runtimes and the egress proxy | Egress CONNECT only, with destinations limited by the lease |
| Egress gateway | Control, space and outbound networks | Control, connector and outbound networks |
| Connector worker without a lease | Network disabled | Network disabled |

Evidence follows `adr.connector-egress-proxy.lease-connect` in the [proof register](../docs/proof.md).
