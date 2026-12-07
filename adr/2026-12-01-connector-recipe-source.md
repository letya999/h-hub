# Connector sources and builds

## Context

Install starts from a link or an exact search result. Tool-hub needs a
reviewable recipe, and egress-gateway owns upstream reads and evidence
collection. Spawn-controller owns builds and worker images.

## Decision

Accept GitHub, OCI, MCP Registry, ToolHive, Docker MCP, Smithery and direct MCP
URLs. Search uses configured registry endpoints and returns bounded facts.
A result names the source, exact pin and provenance. Read a Git declaration
at the pinned commit and OCI metadata at the image digest. A mutable label
can help discover a revision. The approval binds the immutable revision.

Produce account inputs from published declarations such as `server.json`,
Docker MCP fields, Smithery configuration and `.env.example`. Commented
environment alternatives are evidence for account variants. Record their
source and location. Suppress credential values in fetched metadata.
A model may propose the variant, fields and verification call. Mark each
proposal as model-provided and show it in review. The owner approves resolved
hosts, inputs and launch along with the source and pin.

A draft can read tool shape in an isolated launch with credentials and
network disabled. Evidence for an approved account comes from the reviewed
credential-sensitive call. Egress refuses unexplained changes to source,
repository or digest. Rate-limit outcomes carry provider and retry evidence.

Reuse a published image by digest. Build from a pinned source only through
a supported bounded build path. Spawn-controller owns build intent and
cleanup. Review a changed source, launch, delivery, network or inventory
before activation. An identical recipe keeps its approved digest.
Export shipping recipes under `recipes/` and process them through the same
reviewed lifecycle as link-derived recipes.

## Owner decisions

On 2026-12-07 the owner made MCP and CLI from links the default connector
model. This decision supersedes the learn-hermes-hub guidance
`connectors-recipe-ladders-overkill` where it treated dynamic sources as an
exception. General lockfile-driven builds can return with pinned builder
inputs and reproducible acceptance evidence.

## Invariants

Owns invariant `adr.connector-recipe-source.reviewed-pin`.
Owns transferred invariant `adr.catalog-sources-as-data.declared-provider`.
Owns transferred invariant `adr.catalog-sources-as-data.pull-scope`.
Owns transferred invariant `adr.connector-source-discovery.first-link`.
Owns transferred invariant `adr.package-hosts.reviewed-build`.
Owns transferred invariant `adr.shipped-recipe-folder.release-reviewed`.
Owns transferred invariant `adr.platform-recipe-lifecycle.reviewed-once`.

## Rejected

A provider-specific recipe catalog, guessed credential formats presented as
source facts, mutable approval labels and builds with undeclared inputs.
