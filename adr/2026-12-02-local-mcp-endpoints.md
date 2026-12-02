# Give local MCP servers a socket route

Status: accepted.

Register local Streamable HTTP by name on its own read-only Unix socket mount. Use `https://<name>.mcp.hhub.invalid/mcp` or the exact `http://127.0.0.1:<port>/<path>` OAuth resource. Local routes use no DNS and public routes still deny private addresses. OAuth metadata and token calls use the registered socket and same origin. Loopback sign-in requires a loopback form. Local credentials stay with their service. Reuse connector review and inventory admission. Invariant `adr.local-mcp-endpoints.exact-socket`.
