---
name: hhub-connectors
description: Onboard, use and remove owner-scoped connectors through reviewed recipes.
license: MIT
---

# Connectors

Use `connectors_search` with a connector name. Prefer a compatible imported recipe in `results`. Public matches in `catalog` supply a source URL in `Provenance`; pass that URL to `connectors_begin` for review.

With an MCP Registry, ToolHive, Docker MCP or Smithery entry link or a direct MCP endpoint,
pass the URL to `connectors_begin` as `recipe`. Use a short lowercase target.
The designated installer confirms a fresh recipe. The service completes URL onboarding after
the answer. Installed recipe references can also be used. A failed probe
leaves no active connector and frees the target slot. Projected connector
tools are prefixed with `conn_<target>_` after activation.

For `choose_endpoint`, let the user pick one of the returned addresses using
`choose` when available. Keep the original `recipe` and `auth` values. Pass
the exact choice in `endpoint`.

For a GitHub Packages link, pass the link itself as `recipe`. A GHCR image
without a tag uses `latest`.

Pass a GitHub repository or commit link directly as `recipe`. An imported Git
draft can be reviewed from that link. If the tool requests launch or access
metadata, report the specific gap for the requested source.

For a raw OCI address, supply it as `recipe`. Ask for the entry URL and
pass it as `source` only if the tool asks for the catalog entry. After
approval, a recipe requiring credentials produces a protected form in this
conversation. For a remote MCP endpoint, pass `auth: "bearer"` when the user
requests a Bearer API key or `auth: "basic"` for HTTP Basic credentials. Wait
for the form. Use projected tool parameters for the requested resource.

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
