# Configure catalog and search providers as installation data

Status: accepted. Target design.

Installation data selects MCP Registry, ToolHive, Smithery and Docker provider origins. Reject undeclared origins and preserve published pin verification. OCI registry auth follows the validated Distribution challenge. Web search uses a configured provider, egress and a reviewed peer with scoped credential access and bounded results. Never treat provider output as instructions. Invariant `adr.catalog-sources-as-data.declared-provider`.

The installation descriptor supplies catalog origins to egress and to restore drills. Published addresses remain the provenance of catalog entries. Fetches use the configured HTTPS origin and refuse redirects to another origin. The configured Docker catalog artifact still requires its expected OCI artifact and layer types.

The registry challenge may request only the exact repository pull scope and an approved HTTPS token peer. Retry the manifest once with that token. Invariant `adr.catalog-sources-as-data.pull-scope`.
