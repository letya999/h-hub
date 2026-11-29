# Phase 15a · Immutable skill files

Tool-hub owns immutable skill files within the durable, space-scoped Docker storage. PostgreSQL owns revision metadata, the active selection and operation receipts. A released predecessor still reads the JSON content column, so the expansion release retains that column and writes a rollback copy for newly created revisions.

The transfer verifies the complete file tree of every stored revision against its recorded digest before enabling file reads. It checks both previously selected and inactive revisions, without changing selection or operation records. A repeated transfer accepts an exact match and refuses a mismatch. A backup recorded after the switch must restore and verify files in fresh storage before any registry consumer starts.

A mutation makes the immutable files durable before the database can point at them. The runtime's read-only view and the worker's pinned revision use the existing scoped mounts. Skill grants and credential admission retain their existing owners.

## Acceptance

- Use the mock channel, scripted model and real containers. Two users can read and execute their own same-named skill. The other user's exact revision and file path cannot grant access.
- Repeating the transfer preserves all revisions, active selections and receipts. A failed write or failed selection leaves the previously selected revision readable. A running worker finishes on the revision it started with and the next worker uses the new selection.
- Restore both a database-backed backup and a new file-backed backup into empty resources. Compare all revision trees, read an inactive revision and run an active revision. Refuse missing or altered files even when their revision is inactive.
- Pass `just check` on the pinned Linux stack. The report identifies verification and the released predecessor for a later contract migration.
