# memory-hub

[Ownership](../../docs/ownership.md#memory-hub) names the service boundaries.

Memory-hub stages changes to a private vault and publishes only confirmed
revisions. Tool-hub is its sole caller and handles the human confirmation.
Published Markdown is stored on the private `memory-vault` volume. Postgres
holds the head, provenance and derived BM25 terms. Startup verifies the
published files and can rebuild the terms from those files.

## Operations

- `Stage` freezes the text, source, scope and base revision for preview.
- `Publish` accepts the originating job and proposal binding with the
  consumed approval ID as its idempotency key.
- `Recall` returns up to five verified active revisions within 4 KiB.

The [ADR](../../adr/2026-12-01-memory-authority.md) defines the approval and
recovery boundaries. The [phase brief](../../docs/phases/17-brief.md) identifies
the mock-channel, database and restore tests.

## Upgrade

The upgrade provisions the memory database before starting the service.
Existing passport revisions retain their configured tools. To enable memory
for an existing space, use the normal `SubmitLayers`, `Preview` and `Activate`
operations on its platform passport. Add `memory` to the current tool list
and declare its `toolhub` executor while keeping the other configured tools.
Remove `/vault` from `workspace.layout.nodes` if the old platform declared it.
Select `memory.capture`, `memory.search` and `memory.propose` in the layer
chain according to the space's intended access.
