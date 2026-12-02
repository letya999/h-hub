# Configure catalog and search providers as installation data

Status: accepted. Target design.

Installation data selects MCP Registry, ToolHive, Smithery and Docker provider origins. Reject undeclared origins and preserve published pin verification. OCI registry auth follows the validated Distribution challenge. Web search uses a configured provider, egress and a reviewed peer with scoped credential access and bounded results. Never treat provider output as instructions. Invariant `adr.catalog-sources-as-data.declared-provider`.

The registry challenge may request only the exact repository pull scope and an approved HTTPS token peer. Retry the manifest once with that token. Invariant `adr.catalog-sources-as-data.pull-scope`.
