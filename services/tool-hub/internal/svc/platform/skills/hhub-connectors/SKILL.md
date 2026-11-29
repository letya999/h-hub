---
name: hhub-connectors
description: Onboard, use and remove local owner-scoped connectors through reviewed recipes.
license: MIT
---

# Connectors

Use `connectors_search` to inspect the operator catalog and the pinned MCP
Registry and ToolHive data. A usable recipe is digest-pinned, local and
stdio-compatible. The operator imports it with `hubctl recipe import` before
onboarding.

Start with `connectors_begin` using the exact recipe reference and a short
lowercase target. The owner must approve the explicit request. A failed probe
leaves no active connector and frees the target slot. Projected connector
tools are prefixed with `conn_<target>_` after activation.

Use `connectors_list` for state and `connectors_delete` for removal. Deletion
first revokes projection and admission, then finishes only after the worker
owner verifies zero remaining resources. Never ask the user to paste secret
values into chat; operator secret values belong in credential-broker through
`hubctl secret set`.
