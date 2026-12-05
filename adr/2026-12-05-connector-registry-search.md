# Search connector sources in parallel

Status: accepted (owner decision D4, 2026-12-05). Supersedes [live connector catalog](2026-12-02-live-connector-catalog.md) and [connector source discovery](2026-12-03-connector-source-discovery.md).

One catalog adapter cannot read the different source formats, while one adapter per provider would recreate provider branches. MCP Registry and ToolHive share the `server.json` parser; Docker MCP catalog, Smithery, an OCI image carrying `io.modelcontextprotocol.server.name`, and a git link each adapt their source into the same internal record. One converter builds the recipe from that record.

Search is parallel with a per-source timeout and returns source-attributed results. Only facts asserted by the source are used; gaps are model-proposed and visibly confirmed in review. There are no operator provider lists, trust ranks or provider-specific code. OCI use remains digest-pinned and reviewed.
