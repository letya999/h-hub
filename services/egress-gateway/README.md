# egress-gateway

Mediate reviewed tool traffic and public catalog reads. See [ownership](../../docs/ownership.md#egress-gateway).

Public MCP endpoints use HTTPS with no redirects. A deployment can review one
private HTTPS endpoint by setting `HHUB_EGRESS_PRIVATE_MCP` to `URL|IP` in its
Compose environment. The endpoint must present a certificate trusted by the
gateway. User confirmation still governs connection and tool exposure.

For local Docker services, publish each Streamable HTTP MCP endpoint through
`<name>/mcp.sock` in the project `local-mcp-sockets` volume. Give each socket
publisher access to its own subdirectory. Set `HHUB_EGRESS_LOCAL_MCP` to the
comma-separated reviewed names and recreate the gateway. Connect through
`https://<name>.mcp.hhub.invalid/mcp` in the chat. The name is resolved within
the gateway and uses the existing connection and tool confirmation flow.

GitHub and GitLab remote MCP recipes request a user credential through the
connector form. Older connections that depended on an installation token need
to be connected again with the declared access.

For an approved CLI command, `hubctl recipe import @reviewed.json` accepts a
`command:name@version` reference and a `cli` object. Supply the OCI image digest,
tool name, launch argv template and schema, time and output limits, and any
reviewed HTTP peer access. Reconnect previously admitted Git commands using
an approved OCI command recipe with an explicit peer declaration.
An SSH import uses `ssh` with `host`, `port`,
`user`, `host_key`, `tool` and a `launch` plan. A user submits the base64-encoded
private key through the connector form. Egress checks the pinned host key and
returns bounded command output. Activate `ssh.exec` for the intended space.
Connector workers reach CONNECT on the connector network. The service API listens on the control network.
Set `HHUB_EGRESS_PRIVATE_PEERS` to space-separated `ssh=host:port` or `connect=host:port` entries.
When upgrading, prefix entries from the former SSH and CONNECT variables with their protocol before restarting egress.
A CONNECT lease reaches a private address only when the exact authority has a `connect` entry.

To enable web search, declare `web_search` in the installation descriptor
with adapter `searxng-json` and an exact HTTPS search endpoint. Enable JSON
at the provider and grant `web.search` with the `web_search` toolset. A
provider that requires authentication also declares a `credential_ref` from
the egress credential allowlist and a `header`.

Package imports use a `package:name@version` reference and a `package` object
with `lock`, `module` and `tools`. The lock contains `url`, `sha256` and
`base`. Supply a pinned Python base with any required dependencies.

For a catalog image with incomplete access metadata, put reviewed launch
and access recipes in `connector-recipes/access.yaml` under the installation data directory.
Tool-hub reads the file at startup and signs the declarations with each catalog request. Each entry names a catalog source,
image, digest, launch arguments, tools, placeholder environment variable
and approved HTTPS read routes. Keep credential values in the broker.
See the [test fixture](internal/svc/testdata/github-access.yaml) for the format.
