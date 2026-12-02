# Publish approved memory through memory-hub

Status: accepted for the legacy store. The [Git vault](2026-12-03-memory-storage.md) replaces this publication path at cutover.

Memory-hub owns scoped vault revisions and publication. Tool-hub checks the live passport and supplies verified owner, space and run. Capture is a user-turn operation. Capture and proposals stage bounded changes, reject recognized secrets before staging, and use a one-time confirmation of the frozen text and base. Tool-hub queues publication with the answer and rechecks the grant before new publication.

Legacy publication reserves its intent in Postgres, installs an immutable Markdown revision by same-volume atomic rename, then advances the head and derived index in one transaction. Retry verifies the installed hash. An ambiguous write enters uncertain. Forget hides the revision behind a tombstone. Restore verifies published files and rebuilds the index.

Scoped BM25 ranks visible revisions. The adapter pins references per user turn, resolves them against current rights and keeps references in Hermes history. The model gets bounded text as source data. Prior channel messages follow their retention.

## Invariants

- `adr.memory-authority.confirmed-revision` — Refused, expired or stale proposals do not change the vault.
- `adr.memory-authority.recall-scope` — Search and pre-turn recall check current scope, grant and visibility.
- `adr.memory-authority.replay-publication` — File install and head advance recover without a second publication.
