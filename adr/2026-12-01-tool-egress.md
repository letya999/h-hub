# Constrain tool traffic to the reviewed peer

Status: accepted. [Credential application target](2026-12-03-credential-application.md).

Tool-hub admits calls. Stateless egress-gateway validates the reviewed peer and refuses unsafe redirects and address changes. Public routes deny private and infrastructure addresses. Private MCP requires installation review and user approval. The current remote MCP transport is Streamable HTTP. Header application binds to the approved endpoint. Catalogs declare fields and the broker holds values.

CLI and SSH use [reviewed command recipes](2026-12-03-command-recipes.md). SSH checks the pinned host key and allows one bounded command. Shells and tunnels remain out of scope. Ordinary workers have no direct network exit. Invariant `adr.tool-egress.reviewed-peer`.
