# Defer restore without an authoritative source witness

Status: accepted (owner decision, 2026-12-03).

The [keyring drill](2026-12-03-keyring-recovery.md) uses signed, checkpoint-bound evidence from the fenced source. The memory drill reads the authoritative erasure register. Bindings with inadequate evidence require renewed authorization. Keep the live-source prerequisite for the memory restore path.

Defer recovery when the original Postgres is unavailable and the [mixed-version upgrade drill](2026-11-27-release-recovery.md). Reopen when an independent durable witness can demonstrate that a post-snapshot credential revocation and memory purge survive source loss. Run the upgrade drill from independently pinned old and new revisions with a session, vault, workspace, skill revision and keyring evidence at the same restore point.
