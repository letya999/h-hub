# Preserve skill revision identity during recovery

Tool-hub owns skill revisions, source choices and pending publications.
Recovery restores the published revision and source choice with one pending
or completed publication for each committed effect.

On 2026-12-07 the owner chose fresh pre-release schemas. The one-time
transfer from spawn-controller reached the end of its supported lifetime.
Recovery verifies the current revision archive before starting services.

Invariant `adr.skill-cutover.post-write-recovery`.
