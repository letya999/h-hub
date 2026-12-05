# Deliver container credentials through scoped environment leases

Status: accepted (owner decision D6, 2026-12-05). Supersedes the bridge path in [worker bridge](2026-12-01-oci-credential-egress.md) and the peer file and JSON forms in [credential application](2026-12-03-credential-application.md).

Egress-peer substitution cannot place a secret in a container process, while the bridge created a second secret path with placeholder material. For container executors, `application.environment` maps one environment variable to one credential field. A broker lease supplies the value at launch, and `launch.hosts` is the container egress allowlist. Installation builtins use the same path.

Remote MCP delivery is unchanged: egress substitutes the secret at the peer. Bridge placeholders, peer file environment variables and peer JSON keys are removed. This is the temporary mechanism bounded by issue #50.
