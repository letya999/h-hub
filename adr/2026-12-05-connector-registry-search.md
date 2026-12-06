# Search connector sources in parallel

Status: accepted (owner decision D4, 2026-12-05). Supersedes [live connector catalog](2026-12-02-live-connector-catalog.md) and [connector source discovery](2026-12-03-connector-source-discovery.md).

One catalog adapter cannot read the different source formats, while one adapter per provider would recreate provider branches. MCP Registry and ToolHive share the `server.json` parser; Docker MCP catalog, Smithery, an OCI image carrying `io.modelcontextprotocol.server.name`, and a git link each adapt their source into the same internal record. One converter builds the recipe from that record.

Tool-hub searches MCP Registry, ToolHive and Docker in parallel over the existing catalog edge, with five seconds per source. Unavailable sources leave other results intact. The registered MCP namespace is displayed with its source. An OCI image without source evidence verified under [OCI source declarations](2026-12-07-oci-source-evidence.md) requires an explicit catalog entry. Smithery entry links use the public Connect card since the retirement of its API. All proposed facts and OCI pins require review.
