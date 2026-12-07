# Publish approved memory through memory-hub

Status: accepted for the staged publication API. [Git vault storage](2026-12-03-memory-storage.md) governs persistence.

Memory-hub owns scoped vault revisions and publication. Tool-hub checks the live passport and supplies
verified owner, space and run. Capture is a user-turn operation. Capture and proposals stage bounded
changes, reject recognized secrets before staging, and use a one-time confirmation of the frozen text
and base. Tool-hub queues publication with the answer and rechecks the grant before new publication.

Publication reserves its intent in Postgres, commits the Markdown change to the scoped Git repository,
then records its receipt and updates the derived index in one transaction. Retry reuses the operation
commit. An expired intent without a commit ends stale. Restore verifies published facts and rebuilds the
index. [Erasure](2026-12-03-memory-erase.md) defines physical deletion.

Scoped BM25 ranks visible revisions. The adapter pins references per user turn, resolves them against
current rights and keeps references in Hermes history. The model gets bounded text as source data. Prior
channel messages follow their retention.

## Invariants

- `adr.memory-authority.confirmed-revision` — Refused, expired or stale proposals do not change the vault.
- `adr.memory-authority.recall-scope` — Search and pre-turn recall check current scope, grant and visibility.
- `adr.memory-authority.replay-publication` — File install and head advance recover without a second publication.
