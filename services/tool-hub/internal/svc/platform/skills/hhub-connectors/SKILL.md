---
name: hhub-connectors
description: Onboard, use and remove owner-scoped connectors through reviewed recipes.
license: MIT
---

# Connectors

Pass the user's source unchanged as `recipe` to `connectors_begin` and provide a short lowercase target. Accepted sources include installed recipe references, GitHub repository and commit links, GitHub Packages container links, Docker Hub repository links, OCI references on GHCR, Docker Hub and Quay, MCP Registry, ToolHive, Docker MCP and Smithery entries, and direct MCP endpoints.

OCI addresses without a tag select `latest`. Review uses an immutable image digest. GitHub repository links prefer a published image and use its verified commit. A supported standalone Python entry point can still be built offline. If neither is available, give the tool's refusal and ask for a published image or exact catalog entry.

Use `connectors_search` when the user gives only a name. Compatible installed recipes are in `results`. Public matches in `catalog` include a source link in `Provenance` and may include a `Repository` link.

For `choose_endpoint`, let the user pick one of the returned addresses using
`choose` when available. Keep the original `recipe` and `auth` values. Pass
the exact choice in `endpoint`.

For `needs_configuration`, use the returned facts to propose the documented protected read operation. Use `proposal.basic` for HTTP Basic or `proposal.headers` for header authentication. Send field names only. Choose an account type with the user when several documented sets apply. In `proposal.selected`, include the optional fields needed by the chosen account type. If the catalog omits tools, propose exact documented names in `proposal.tools` so they can be reviewed together with the recipe. For an account-specific URL set `proposal.origin_field` and leave `proposal.origin` empty. The service collects the URL and credential values in protected forms after approval.

For direct MCP, set `auth` to `bearer` or `basic` when the user requests that authentication. Follow `reason` and `error` for refusals. Ask for a catalog entry only when requested, an exact tag or digest for ambiguous images, and a retry after the reported reset for GitHub throttling. Report the returned cause when a repository cannot be found. Wait for pending confirmations and forms. Active tools use the prefix `conn_<target>_`.

Call `connectors_delete` once per deletion request. Use `target` for one,
`targets` for several, or `all: true` for all current connections. The chat
gets one confirmation for that exact list, then progress and the final result.
For a follow-up use `connectors_list` with `include_history: true`. Report a
connector removed only when it is `gone` and has a receipt. Never ask the user to paste secret
values into chat; operator secret values belong in credential-broker through
`hubctl secret set`.

Use `connectors_edit` with `retry` after a failed attempt, `resend` when a pending connector needs a new
form, `rotate` to replace the access of an active connector, or `restart`
to check and restart its existing launch. State which action was requested
and wait for its result before claiming success.
