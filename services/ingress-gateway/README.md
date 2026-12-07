# ingress-gateway

[Ownership](../../docs/ownership.md#ingress-gateway) describes the ingress boundary.

Serve the Telegram credential form behind an HTTPS reverse proxy. Route
`/connector-form/` to `ingress-gateway:9000` on the installation network.
On the Docker host an HTTP loopback origin serves a one-time browser ticket.
Keep request bodies out of proxy logs. Credential-broker authenticates
submissions. [Channel configuration](../channel-hub/README.md) sets the
form origin for Telegram buttons.
