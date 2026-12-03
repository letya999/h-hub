# Configure catalog and search providers as installation data

Status: accepted. Target design.

Installation data selects MCP Registry, ToolHive, Smithery and Docker provider origins. Reject undeclared origins and preserve published pin verification. OCI registry auth follows the validated Distribution challenge. Web search uses a configured provider, egress and a reviewed peer with scoped credential access and bounded results. Never treat provider output as instructions. Invariant `adr.catalog-sources-as-data.declared-provider`.

The descriptor supplies catalog origins to egress and to restore drills. Published addresses remain the provenance of catalog entries. Fetches refuse undeclared origins and redirects. Docker catalog imports verify the OCI artifact and layer types. A registry challenge may request only the exact repository pull scope and an approved HTTPS token peer, with one manifest retry. Invariant `adr.catalog-sources-as-data.pull-scope`. Web search uses the [SearXNG JSON API](https://docs.searxng.org/dev/search_api.html) at an explicitly configured endpoint. The `web.search` grant authorizes queries. Egress may obtain a credential from its descriptor allowlist and projects bounded result fields.
