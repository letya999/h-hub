# Phase 14c storage migration and release

## Workspace and registry ownership

The following commits are the revisions on main. The [combined protected check](https://github.com/letya999/h-hub/actions/runs/46198935696) tested `d2249f51dee0681d5c93794f87df9a70ebf44129` in [PR #29](https://github.com/letya999/h-hub/pull/29).

| Wave | Commit on main | Acceptance evidence |
| --- | --- | --- |
| 15 | `2bcb066` | Stopped writers, copied workspaces to a dedicated volume, compared the contents and rehearsed restore and rollback. |
| 16 | `c4433f4` | Tool-hub became the file owner. The drill recovered workspace data from both backup layouts. |
| 17 | `046313c` | Repeated transfer compared revisions, choices, receipts and pending publications per space. |
| 18 | `5e4006d` | Clients and writers used tool-hub. A skill executed with its scoped credential and the drill recovered a revision created after cutover. |
| 19 | `9f18cd2` | The full local suite and backup drill used one source tree. Nine databases were restored, 23 broker connections reopened, the workspace file and saved markers were recovered and the selected skill mounted read-only. |
| 20 | `9c26bdc` | The 8,000-line service limit passed its architecture test and the full gate. Mandatory e2e took 452 seconds. |

The wave 20 author was the repository's only CODEOWNER. GitHub refused assignment to the author. The owner delegated the change and the decision is recorded on the PR. [Owner decision](https://github.com/letya999/h-hub/pull/31#issuecomment-7253500881) · [PR #31 check](https://github.com/letya999/h-hub/actions/runs/46201672108/attempts/2) · [Accepted main check](https://github.com/letya999/h-hub/actions/runs/46245488182)

## Wave 21

The cutover first shipped with the six original tables in [v0.0.15](https://github.com/letya999/h-hub/tree/v0.0.15) at `278f34fb7d7adff2716fd3f9a9cf28939f971755`. The following change removes them and their view only after a verified transfer or on a fresh installation with empty source tables. It preserves the authoritative revisions, choices, receipts and outstanding publications in tool-hub. The offline command refuses mixed backups whose original passport contents cannot be accounted for.

| Precondition | Evidence |
| --- | --- |
| Backup recovery | The backup from the v0.0.15 tree restored nine databases, the broker and saved session. The restored runtime recovered the workspace file and mounted the selected revision read-only. |
| Upgrade | The operator command preserved the actual v0.0.14 passport seed through v0.0.15. Running `just skill-cutover` on the previously installed mock stack reached schema version 8 and left zero source registry relations. The target retained the original text, a post-cutover revision and its receipt. |
| Fresh install | The migrations completed against an empty Postgres database. The source contained none of the six tables or the view. |
| Execution | The mock channel installed the reviewed package through tool-hub, resolved its specific resource and ran the selected script in a worker with a bound credential. Revocation denied the next execution. |
| Space removal | The controller removed a disposable space after the source tables were gone. Its storage outbox still asks tool-hub to purge the workspace and registry. |

[Upgrade and fresh schema tests](../../tools/skill-transfer/retire_db_test.go) · [Source accounting](../../tools/skill-transfer/passport_source_db_test.go) · [Mock-channel skill execution](../../test/e2e/channel/skill_execution_test.go) · [Operator procedure](../validation.md)

The first recovery rehearsal caught the offline check treating PostgreSQL's autovacuum as a client. A separate run reproduced the distinction with a live autovacuum worker. The database regression continues to require refusal when another client is connected and the service role cannot see its backend type. [Connection check](../../tools/skill-transfer/transfer.go) · [Database regression](../../tools/skill-transfer/transfer_db_test.go)

Repeated freeze tests reproduced a blocked worker reconciliation loop. The Go stack showed a write to `memory.reclaim` waiting in the file poller after partial reclamation. A single system write surfaces that result. The freeze scenario checks the completion marker while the worker is paused, measures reclaimed memory and verifies that the same shell resumes with its state. [Worker test](../../test/e2e/lifecycle/worker_test.go)
