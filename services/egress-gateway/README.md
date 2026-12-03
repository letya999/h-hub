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

The installer stores credentials through `hubctl secret set`. The built-in
references end in `egress-github`, `egress-gitlab`, `egress-gitlab-mcp` and
`egress-ssh`. GitLab MCP uses a provisioned OAuth access token with the MCP
scope. The GitLab Git command uses a repository-read token. The SSH credential
is a JSON value with `host`, `user` and `privateKey`, bound to one peer.

For an approved command, `hubctl recipe import @reviewed.json` accepts
`{"ref":"command:repo@1","command":{"operation":"CLITransport","provider":"github","repo":"owner/repo"}}`.
The fixed Git command reads HEAD. The SSH form uses `SSHExec`, an approved
`host`, `user` and `host_key`. It returns UTC time from the pinned peer.
Activate `ssh.exec` for the intended space. Review public onboarding by
activating `connectors.review` alongside `connectors.manage` for the installer.

Package imports use a `package:name@version` reference and a `package` object
with `lock`, `module` and `tools`. The lock contains `url`, `sha256` and
`base`. Supply a pinned Python base with any required dependencies.

For a catalog image with incomplete access metadata, put reviewed launch
and access recipes in `connector-recipes/access.yaml` under the installation data directory.
Tool-hub reads the file at startup and signs the declarations with each catalog request. Each entry names a catalog source,
image, digest, launch arguments, tools, placeholder environment variable
and approved HTTPS read routes. Keep credential values in the broker.
See the [test fixture](internal/svc/testdata/github-access.yaml) for the format.
