# Phase S3 · Local checks and CI

## Scope

Use shared image builds and independent CI jobs. Keep local feedback fast
with one persistent test Postgres and targeted e2e. Keep the test suite and
the proof IDs. Remove installation rehearsal from routine stack startup and
retire N−1 rehearsal before v0.1.0. S4 owns changes to service responsibilities.

## Owners

Ownership base: aa612e86571f1bc06c86f42c877c389c96be89da

| Kind | Item | Owner |
|---|---|---|
| concept | proof register | repository |
| concept | gate | repository |

## Readiness

| Criterion | Named test or measurement | CI group |
|---|---|---|
| CI builds once and aggregates required checks and proof reports | TestWorkflowGraph, TestTraceExecutedRequiresPassedRefusal | static, ci-ok |
| Every e2e test has a group and every selected test emits evidence | tools/ci/e2e-coverage.sh, TestTraceExecutedRequiresPassedRefusal | static, e2e |
| Postgres and Linux tools start independently of the product stack | elapsed just fast | unit-db |
| Product startup works with empty Postgres and pinned images | e2e, backup and restore | e2e, nightly |
| Pull requests complete within 12 minutes, docs-only within 3 and e2e groups within 6 | job duration | ci-ok |

Use the pinned Hermes, Postgres, dev and worker images in deployment.
Report observed wall times separately from local or planned timings.
