# Phase 15a · Immutable skill files

Tool-hub stores each revision as a single immutable tree in its space's
subdirectory of the durable Docker volume. The selected runtime view uses
hard links to those files. Each worker mounts its exact revision read-only.
PostgreSQL stores metadata, selections and receipts, plus the retained JSON
copy for the previous release.

The transfer enumerates every database revision, checks the complete tree
against its released digest and marks the verified rows in one transaction.
The registry starts serving after verification and runtime view preparation.
New writes follow the same order: persist and verify the tree, then commit
the selection. Startup rebuilds the runtime view from the selection.

## Local acceptance

- The pinned `just check` gate passed through `just check-container`.
  The full mandatory e2e suite took 561 seconds. Revision isolation ran
  in the parallel control group under the existing ten-minute limit.
- The two-user test passed on the mock channel, scripted model and real
  Docker. Both users read and ran their own same-named skill. An exact
  foreign revision was refused for reading, editing and running. The Docker
  mount table and file access proved that the runtime and worker mounts
  exposed only the authorized subtree. A running worker finished on its
  original revision and a new worker returned the updated contents.
- The database test passed with the transfer run twice. It preserved the
  inactive files, active selection and operation receipt. It checked a
  nested binary resource, rollback after staging, and hash refusal for
  missing or altered inactive content.
- The format-2 backup from `20261129T123511Z` migrated and verified 28
  revisions. The format-3 backup from `20261129T124327Z` restored and
  verified 36 revisions. Both runs used empty databases and volumes.
  Both exported and read an inactive revision and ran the selected
  revision in a real worker via the mock channel. The execution replays
  retained the complete skill database and archive. They used the probe
  session and an empty control database in place of unrelated test data.
- Removing a file from the inactive revision and altering the same
  file each stopped the format-3 restore before any application service
  launched. The archive checksums were regenerated for the two damaged
  test copies so the refusal came from revision verification.

## Removing the PostgreSQL copy

Let **N** be the first published tag containing migration
`0010_skill_revision_file_digest.sql`. Release N retains and updates
`skill_revisions.content` so N−1 can still read revisions written in N.
The earliest removal is a separate migration in the following release,
marked `-- contract-of: <tag of N>`. Proceed after all spaces pass full
file verification and a fresh format-3 restore, and once the supported
rollback target reads skill files. Keep the offline conversion path for
any supported database-backed backup.
