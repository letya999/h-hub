# Store one Git vault per owner and space

Status: accepted (owner decision, 2026-12-03). Target design.

Memory-hub owns a private local Git repository for each `(owner, space)`. Use [go-git
v5.19.3](https://github.com/go-git/go-git/releases/tag/v5.19.3) for worktree and object operations. The
workspace and harness stay outside the repository. Migrate all still-published facts and their
provenance before retiring the previous store.

Postgres owns operation receipts and line-hash provenance. Record the run, origin, file edits and base
blob hashes in the intent. Use the space mutex and Postgres advisory lock during each Git write. Write
and sync files, commit with an `Op-Id` trailer, then record applied and the provenance in the FSM
transaction. An immutable files-and-index snapshot of HEAD replaces the prior snapshot after
publication.

Recovery checks for the operation trailer before retrying. Without a commit, reset the worktree and
retry only against matching base blobs. A changed base ends stale. Reconcile pending operations before
compaction. Sync the replacement and parent directory and recover incomplete renames before publication.
Invariant `adr.memory-storage.atomic-head`.
