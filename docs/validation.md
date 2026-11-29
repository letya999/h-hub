# Validation and evidence

## What counts as evidence

- Unit and database tests prove code behavior at their boundary only.
  A fake or fixture is never a live peer.
- Contract fakes prove conformance of both transports, never a live
  service.
- The e2e suite proves system behavior: the mock channel, the scripted
  model, real containers, no LLM anywhere (rule 19). A red e2e blocks
  merge.
- Live evidence means the real stack with a recorded artifact, and it
  is recorded per release: the phase report names the tested commit
  and the CI run.

"Verified" without naming the artifact means fixtures only.

## The capability triple

Every capability, toolset and tool carries a mandatory e2e on the mock
channel with the scripted model: a granted call passes end to end, the
ungranted tool is absent from the projection, and a direct call
without admission is refused. `TestCapabilityTriples` generates the
set from the same catalog file grant validation resolves against, so a
new catalog entry grows its own checks; `TestGrantRevocation`
exercises revocation taking effect on the next call.

## The scripted model

`test/scripted-model` is an OpenAI-compatible test container. Compose
starts it only in the explicit `test` profile (`just stack-test`), never
in the product stack. Scenarios are hand-written YAML
`expect -> respond` steps; a mismatched expect or an unused step fails
the test. There is no fuzzy matching and no LLM in any gate — model
behavior in tests is deterministic, so a red test names a code defect,
never model noise.

## Traceability

Three ID classes: `adr.<slug>.<invariant>`, `cap.<name>`, `sys.<name>`
(rule 29). Tests link one way, test -> ID, through `testkit.Req` and
`testkit.Deny` markers. The trace gate fails on an ID without an
executed check and on a link to an unknown ID. The register with
statuses and owning services is `docs/invariants.md`.

## Standing unproven boundary

The boundary of what nobody must assume working is machine-checked,
not a prose list here: every `deferred` row in `docs/invariants.md` is
an open claim, and a partial test does not make a deferred claim
proved. When a phase moves a claim to proved, the phase report names
the tested commit, the CI run and the scenario that now rejects the
forbidden path.

The current concentration of open claims is phase 14c (terminal
hardening, freeze-vs-reclaim admission, workspace durability across
restore, consistent-release recovery) — see the deferred rows before
relying on any of them.

## Workspace storage transfer

Before switching an existing installation, keep its current Compose file
and image pins. Quiesce job intake, drain runtimes and workers, remove the
drained containers, and stop the services mounting the old render or new
workspace volumes. Run `just workspace-transfer forward` with the new
descriptor and verify the result before starting the new Compose stack.
The command compares both trees and keeps the source available.

For rollback, stop the writers again and run
`just workspace-transfer rollback` before starting the saved installation.
Rollback requires identical trees and preserves the newer volume if they
differ. The copy and rollback, including a refused live transfer and a
refused rollback after a new write, run in
[TestWorkspaceStorageTransfer](../test/e2e/lifecycle/workspace_transfer_test.go#TestWorkspaceStorageTransfer).
The backup drill restores the workspace into a disposable volume and
checks a file through the restored runtime alongside the Hermes session.

## Workspace file ownership

After the workspace transfer, keep runtimes, workers, spawn-controller and
tool-hub stopped while running `just skill-projections-transfer`. It
separates the generated skill directories from user files and verifies the
copy. The backup drill accepts both workspace archive formats and restores
generated projections into their own volume.

[TestWorkspacePrepareAndPurgeAreSpaceScoped](../services/tool-hub/internal/svc/workspace_ops_test.go#TestWorkspacePrepareAndPurgeAreSpaceScoped)
exercises mount preparation and deletion. The concurrent edit and read-only
cases are covered by
[TestWorkspaceSerializesConcurrentEdits](../services/tool-hub/internal/svc/workspace_files_test.go#TestWorkspaceSerializesConcurrentEdits)
and the [channel workspace checks](../test/e2e/channel/workspace_test.go).

## Skill registry cutover and recovery

Keep the old Compose file and image pins. Quiesce intake, drain the
runtimes and workers, and capture a restorable backup while the broker is
still available. Stop spawn-controller and tool-hub before transferring
the registry. If skill projections still share the workspace volume,
split them with `just skill-projections-transfer` while neither volume is
mounted by a running container.

Run `just skill-cutover` with Postgres available. It compares the copied
revisions, choices, receipts and pending publications before committing
the transfer marker in tool-hub's database. Start the new release with
`just stack`. Fresh installations bootstrap an empty registry during
stack setup. An existing installation needs the offline transfer before
the new writer starts.

For the release after `v0.0.15`, rehearse recovery, an upgrade, a fresh
installation and execution from tool-hub before retiring source tables.
Run `just backup with-session` and `just restore-drill` before the upgrade.
Stop both registry services, then run `just skill-cutover` from the new
revision. This releases the six superseded tables and their view in
spawn-controller. Pending source publications copied to tool-hub are
marked complete. Unrelated outbox work retains its prior state.
[A stopped upgrade and fresh installation](../tools/skill-transfer/retire_db_test.go)
exercise the same migrations as service startup.

Before the new writer or its publication loop starts, an operator can
restore the verified baseline and deploy the previous pins. After the new
release accepts an edit or publishes a projection, recover forward from
the marked tool-hub database or from a backup that includes those
changes. `just upgrade` refuses to cross the writer switch.

`just restore-drill` verifies the database dumps and restores the files
and projections into fresh volumes before either registry service starts.
Historical format-1 archives contain co-stored projections and format-2
archives contain a separate projection archive. A restored database with
the cutover marker already carries the authority, including edits made
after the switch. For older backups the drill runs the offline transfer
against its isolated Postgres. The transfer's database boundaries are
covered by [the registry rehearsal](../tools/skill-transfer/transfer_db_test.go).

## Test shape and cost

Tests run in parallel, without `time.Sleep`, without env dependencies,
without `t.Skip` (rule 20). The mock channel replaces Telegram in
e2e. Test hygiene is enforced by the `tools/gates` testhygiene gate,
not by review.
