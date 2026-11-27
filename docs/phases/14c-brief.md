# Phase 14c · Architecture alignment

Each numbered change ships in its own commit after its acceptance check
and the repository gate pass. Tests use the mock channel, scripted model
and disposable spaces. A release report records the tested commit and CI run.

## Execution

1. Exercise terminal owner approval for both command forms through tool-hub.
   Observe the workspace before the answer, after a refusal and after replay
   of an approved call. An approved append must appear exactly once.
2. Define the allowed runtime and child environments. Check both processes
   using an image with an extra harmless variable.
3. Distinguish idle freeze from memory reclaim. Measure reclaim on a supported
   Linux host and prove that an active command finishes and an idle session resumes.
4. Persist terminal session ownership, generation, digest and cursor in tool-hub.
   Prove restart, revocation, spill reads and lease cleanup.

## Service configuration and contracts

5. Record ownership of workspaces, skills, harness configuration, passports
   and secret leases in an owner-reviewed ADR. Verify the review requirement.
6. Derive service endpoints and render mounts from deployment declarations.
   Check config loading, CLI, restore, README and generated Compose together.
7. Deliver the worker policy to its consumers explicitly. Verify the harness
   image pin and keep filesystem access out of wire contracts.
8. Give each request TTL, admission limit and editable timeout one source.
   Exercise the boundary and passport narrowing.
9. Move Hermes configuration, native inventory, masking and plugin settings
   into harness-runtime. Verify the tool projection, digest and read-only config.
10. Declare optional model infrastructure and the scripted test profile.
    Verify where Docker access is required in production, backup and tests.
11. Verify network reachability and authorized operations independently.
    Exercise service-token bootstrap and its proof of key possession.
12. Resolve the ownership and caller of GetRunSession. Remove an unused
    operation or test the declared caller and its edge.
13. Route deadline updates through shared/fsm and exercise concurrent updates
    and rollback.
14. Derive Telegram progress from the authoritative state. Verify restart,
    duplicate delivery and out-of-order progress events.

## Storage migration and release

15. Separate workspace storage from rendered service configuration.
    Rehearse copy, integrity checks, restore and rollback with writers stopped.
16. Move workspace file operations into tool-hub and retire the spawn endpoint.
    Exercise isolation, read-only paths, concurrent writes and volume retention.
17. Prepare a repeatable transfer of skill revisions, choices, receipts and
    pending publications. Compare the data per space before switching ownership.
18. Switch all skill writers and clients to tool-hub. Exercise immutable
    projections, scoped broker leases and recovery after a post-cutover write.
19. Enforce service ownership and deployment boundaries in CI. Run the
    terminal, workspace, skill and restore acceptance checks on one revision.
20. Restore the 8,000-line service budget in a separate owner-reviewed commit.
21. In the following release, remove superseded skill tables after verifying
    backup recovery, upgrade, fresh install and execution from the new registry.
