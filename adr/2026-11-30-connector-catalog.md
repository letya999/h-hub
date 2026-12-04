# Tool-hub owns the reviewed connector catalog

Status: accepted. Evidence in the [proof register](../docs/proof.md).

Tool-hub stores MCP and CLI recipes and reviewed tool schemas. Name and version resolve to one digest. Catalog metadata is untrusted. A linked principal with `connectors.review` approves the source, digest, launch, access and inventory even in auto-approval mode. Undeclared tools require a separate review. MCP list-change notifications prompt a fresh inventory comparison. A changed reviewed digest marks the connector stale until review. Local stdio receives only approved environment names. Progressive tool discovery is tracked in [issue #47](https://github.com/letya999/h-hub/issues/47). Consume the answer and enqueue work in one transaction. A management grant can bind reviewed recipes in its space. Recheck live rights before publishing.

The tools passport selects targets by alias. Explicit lists constrain both projection and admission. Existing passports without the field select approved live targets. Render the resolved aliases in `tools.yaml` and refresh after binding. [Recipe target](2026-12-03-connector-recipe-contract.md). Invariant `adr.connector-catalog.review-required`.
