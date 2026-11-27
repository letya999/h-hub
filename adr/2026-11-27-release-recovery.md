# Recover a release as images plus a coherent data set

Records working backup components and the required 14c recovery boundary. End-to-end recovery of user files is open.

## Context

A healthy replacement service or a resumed Hermes conversation is insufficient evidence that a user retained their files and accepted edits.

## Decision

Create the backup in a private staging directory, verify its components and publish by rename. Include install keys and KEK, broker key and encrypted snapshot, install config, roles and service dumps, workspace bytes, skill state and Hermes session archives including committed SQLite WAL data. Treat the entire bundle as a credential-bearing artifact. A checksum detects accidental damage. Co-located keys and data make access to the bundle equivalent to access to the installation. Record release/schema and image pins and the exact manifests covered.

Restore into isolated fresh volumes and networks. Verify manifest and compatibility before starting writers. Restore roles and databases, key material and broker snapshot, then the per-space files and session volumes. Rebuild projections, validate installation identity, resume a saved conversation and read a pre-backup workspace sentinel. Check both fresh-install and N−1 operation against expanded schemas. No down migrations. Phase 14c writer transfers require a quiescent cut or a defined reconciliation protocol across stores.

Drain running work and verify it has settled before image changes. Record *all* previous participating images, smoke the new revision, and verify restored pins on failure. Schema/data rollback must account for post-upgrade writes. Today the backup loops over service dumps and session volumes at different times and omits the workspace render volume. `SHA256SUMS` excludes `conf/` and the database list. The upgrade script ignores drain errors, omits tool-hub from its saved service list and exits under `set -e` if Compose fails before the smoke rollback branch.

The blueprint's recovery objectives are 24 h of potential data loss, service restored within 1 h, seven daily and four weekly copies, and a monthly drill. Record actual timings. After restoring a snapshot taken before a credential revocation, keep issuance closed until revocations are reconciled or the owner reapproves the affected bindings. The existing drill checks that the broker opens and lists its connections. It does not establish this freshness boundary.

## Rejected

Copying live database and session files without their own consistent capture, or rolling images back onto incompatible data, can produce an apparently healthy but incomplete installation.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.release-recovery.consistent-release` — A failed mixed-version upgrade must recover all participating pins and preserve the workspace, session and skill writes at the declared restore point.

[Capture](../tools/backup/backup.sh), [restore drill](../tools/backup/restore-drill.sh), [session archive](../tools/backup/session-archive.py), [N−1 smoke](../tools/backup/nminus1-smoke.sh), [image upgrade](../tools/upgrade/upgrade.sh), [schema decision](2026-11-22-store.md).
