# Agent Skills packages and live delivery

Status: corrected (2026-11-27).

**Owner correction, 2026-11-27.** The original acceptance line incorrectly
attributed the placement of the skill registry to the owner. Phase 13
implemented the registry in spawn-controller. The owner rejected that
placement and directed phase 14c to move skill management and workspace file
operations to tool-hub. The description below records the phase 13
implementation. The migration and its acceptance checks belong to phase 14c.

## Context

Phase 13 stored Markdown bodies in workspace passports and froze the
catalog at conversation creation. Skill edits depended on persona
rights. The package format needs resource files and executable entry
points, and installed packages need to change within a conversation.

## Decision

Spawn-controller owns immutable Agent Skills packages by space, source,
name and revision. It resolves source choices before exposing search,
activation or resource reads. Workspace passports describe the mount.
Tools passports choose projections. Grants authorize the individual
operations. Publication refreshes the mounted workspace projection through
the existing outbox.

The adapter requests a bounded metadata catalog at model admission and
stores skill result links in the Hermes conversation. The model gets
instructions or resource bytes after resolving a link against the live
space. Native Hermes skill roots are masked. Owners can import and select
packages from the pinned harness image through the controller.

Skill scripts execute in the existing worker with their exact package
tree mounted read-only. An operator binds one credential reference to a
space, package revision, script and slot. The broker returns the bound
fields only to spawn-controller. The controller stages the envelope
through Docker exec stdin for cellinit to consume once. The script gets
open file descriptors, while the tool result carries status only.

## Rejected

- Inline skill content or source settings in passports. Package
  publication would inherit passport activation costs and responsibilities.
- Native and managed discovery in parallel. Disabling a source would
  leave an independent way to load its package.
- Passing credential fields in tool arguments or in the worker's creation
  environment. Both surfaces outlive the intended execution scope.

## Invariants

- adr.agent-skills.live-publication — container e2e with one runtime and
  conversation across publication and activation.
- adr.agent-skills.scoped-credential — container e2e with an approved
  script, a broker binding and a redacted execution result.
