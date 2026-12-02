# Resolve published entries and OCI addresses to one recipe

Status: accepted. [Structured recipe target](2026-12-03-connector-recipe-contract.md).

Resolve MCP Registry and ToolHive entries at request time. Smithery supplies direct remote endpoints. Docker MCP supplies a verified catalog blob with pinned stdio OCI or a remote endpoint. For multiple eligible endpoints the user chooses before review. The recipe pins that endpoint and preserves published header bindings when Bearer is requested.

Discover official Registry versions from OCI label `io.modelcontextprotocol.server.name`. Fall back to the published ToolHive index or Docker catalog for `docker.io/mcp`. Match the repository and Linux manifest digest, including any explicit tag or digest. If metadata omits safe delivery, use a reviewed digest-specific installation access file. Tool-hub reviews the pin, original command and working directory, tool inventory, peer and credential fields together. Refuse unsupported delivery. Invariant `adr.connector-recipe-source.reviewed-pin`.

Target. Tool-hub stores reviewed access and declared peers in the recipe. It binds those facts and the credential reference to each authenticated request. Egress validates the request and enforces its peers without holding a second access catalog.
