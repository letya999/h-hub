# Transfer the immutable skill registry with its pending work

Implements the ownership direction recorded by the owner in the corrected phase 13 ADR. Cutover and rollback are design work pending review.

## Context

Phase 13 has live skill discovery and scoped credentials. Moving only the package files would lose source selection, action receipts or an approved publication waiting in the outbox.

## Decision

Tool-hub becomes the sole writer of immutable package revisions, source choices, edit receipts and publication intent. A package consists of `SKILL.md`, metadata, resources and optional executable scripts. A revision covers the entire file tree. Preserve discovery by bounded metadata, read/activation of the selected live revision, on-demand resource reads, scanning, explicit human approval for reviewed changes and a read-only published tree. Generic file tools cannot edit a published package. A skill cannot add grants or turn its instructions into approval.

Keep broker bindings scoped to owner, space, package revision, script and slot. The reviewed script receives only its materialization. Tool output carries status, and native discovery stays masked. Moving registry ownership does not transfer Docker authority or credential storage. Prove the skill execution path applies the same child isolation as the terminal. Cellinit currently dispatches skill execution on a separate path.

Freeze old writers and drain or transfer outstanding publications. Take a restorable baseline. Copy and compare revision digests, selected sources, receipts and pending effects per space. Switch all writers and clients together, including operator paths and the broker edge. If verification fails before a new write, restore the old writer from the baseline. After the first new write, quiesce and reconcile those writes and effects before enabling the old writer, or recover forward. Rehearse both branches. Drop old tables only in the following release after fresh-install and backup recovery checks.

In the current worker a skill goes through `execSkill` and the direct process launcher; an ordinary terminal session goes through the hardening shim. This matters most for scripts that receive a broker credential. Keep the reviewed file-descriptor delivery while unifying the isolation check, then verify both entry points. [Skill launcher](../cmd/cellinit/internal/cellinit/exec.go), [terminal launcher](../cmd/cellinit/internal/cellinit/session_linux.go).

## Rejected

Dual writers would allow a stale source choice to publish the wrong revision. Rolling back only the image after a new write would discard accepted edits.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.skill-cutover.post-write-recovery` — After the first post-cutover edit, recovery must retain that revision, its source choice and exactly one pending or completed publication.

[Owner correction](2026-11-27-agent-skills.md), [current tool path](../services/tool-hub/internal/svc/skills.go), [publisher](../services/spawn-controller/internal/svc/skill_publication.go), [worker dispatch](../cmd/cellinit/internal/cellinit/http.go), [current skill e2e](../test/e2e/channel/skill_execution_test.go#TestSkillExecutionCredentials), [14c items 17–21](../docs/phases/14c-brief.md).
