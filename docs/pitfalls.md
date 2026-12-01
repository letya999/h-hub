# Pitfalls and their checks

[Ownership](ownership.md) describes built and target placement. Subsequent
phases may tighten gates as the corresponding implementation moves.

| Rule | Check or evidence |
|---|---|
| Hermes owns the turn loop. Start the pinned upstream image through the adapter. | `TestHermesPinnedProcess` and `tools/hermes/verify-pin.sh` |
| Name the real component in each readiness criterion. Registry fixtures establish parsing. | Brief review and S5 live checks |
| Use real workers, broker and mock transport for connector acceptance. | `TestConnectorLifecycle` |
| Only spawn-controller manages Docker. | `TestProductDockerSocketOnlySpawnController` |
| Durable files and skill revisions belong to tool-hub. | `TestSkillRevisionsAreScopedAndPinned` and mount checks |
| Only the adapter understands Hermes formats. | `TestWriteConfigTranslatesNeutralProjection` and S4 placement review |
| Channel-hub is a transport adapter. Task-engine is the target owner of conversation bindings. | Ownership gate and S4 contract tests |
| Stop and resolve an unowned concept before coding. | Brief owners and ownership coverage |
| Keep one rights decision, one owner predicate and one outbox dispatcher. | Single-decision gate for existing boundaries and S4 consolidation |
| Contracts hold wire types, clients and fakes. Move domain code to its owner. | Ownership review and S4 alignment |
| Keep one effective passport digest and one grant catalog. | `TestUnknownLayerGrantIdentifiesSpace` and descriptor/capability gates |
| A declared operation is authority distinct from TCP reachability. | `TestServiceEdgeMatrix` and dead-edge gate |
| State transitions use the shared FSM. Uncertain effects require a decision. | `TestCASRace`, `TestKillUncertain` and FSM write gate |
| Reserve mutable target resources under their owner and verify teardown. | `TestConnectorAmbiguousCleanupStaysIncomplete` |
| Changes to phase proof assignments and deferred product scope require an owner decision. | Proof register, phase plan and CODEOWNERS |
| Pre-0.1.0 compatibility cleanup follows the phase plan. | Owner decision and S3/S4 review |
| Work in one checkout, on one phase branch, with one Compose project. | PR review and local checkout inventory |
| Keep local checks on one persistent test Postgres. Run affected e2e groups separately. | `just fast`, `just e2e <group>` and the CI graph |
| Reuse CI images by digest once the S3 build publishes them. | S3 build verification |
| Evidence comes from the named CI test on the reviewed revision. | Executed trace gate and CI links in each PR |
| Write to the owning document. Keep briefs short and reports in PRs. | Docs budget and brief gate |
| On Windows, pass Docker paths through PowerShell and test in pinned Linux. | Windows-path and MSYS directory gates |
| Keep secrets out of environment, argv, logs and inspect. Deliver credentials by lease. | `TestSecretsAbsentFromDumpLogsInspectAndAnswer` and Gitleaks |
| Pin base images by digest. | Pin verification and remaining image pins in S3 |
| Assert at an owned boundary with deadline-based waits. Keep a regression for each fix. | Test hygiene and fix-needs-test |
| A missing input or configuration is refused. | `TestMissingConfigRefused` and `TestStoreMissingDatabaseRefusesStartup` |
| Keep externally visible strings in both locale catalogs. | Locale catalog tests and review |
