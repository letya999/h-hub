# Pitfalls and their checks

[Ownership](ownership.md) describes built and target placement.

| Rule | Check or evidence |
|---|---|
| Hermes owns the turn loop. Start the pinned upstream image through the adapter. | `TestHermesPinnedProcess` and `tools/hermes/verify-pin.sh` |
| Name the real component in each readiness criterion. Registry fixtures establish parsing. | PR review and live checks |
| Use real workers, broker and mock transport for connector acceptance. | `TestConnectorLifecycle` |
| Only spawn-controller manages Docker. | `TestProductDockerSocketOnlySpawnController` |
| Durable files and skill revisions belong to tool-hub. | `TestSkillRevisionsAreScopedAndPinned` and mount checks |
| Only the adapter understands Hermes formats. | `TestWriteConfigTranslatesNeutralProjection` and placement review |
| Channel-hub is a transport adapter. Task-engine owns conversation bindings. | Ownership coverage and contract tests |
| Stop and resolve an unowned concept before coding. | Ownership review and coverage |
| Keep one rights decision, one owner predicate and one outbox dispatcher. | Single-decision gate |
| Contracts hold wire types, clients and fakes. Move domain code to its owner. | Ownership review |
| Keep one effective passport digest and one grant catalog. | `TestUnknownLayerGrantIdentifiesSpace` and descriptor/capability gates |
| A declared operation is authority distinct from TCP reachability. | `TestServiceEdgeMatrix` and dead-edge gate |
| State transitions use the shared FSM. Uncertain effects require a decision. | `TestCASRace`, `TestKillUncertain` and FSM write gate |
| Reserve a connector slot before claiming a long build. Give long effects their own bounded claim and verify teardown. | `TestReviewedBuildReservesSlotBeforeSlowBuild` and `TestConnectorAmbiguousCleanupStaysIncomplete` |
| Record owner decisions on scope and proof requirements in ADRs. Record release evidence with the reviewed revision. | Docs budget, trace gate and CODEOWNERS |
| Compatibility cleanup follows the store ADR. | Migration review |
| Work in one checkout per writer, on a short-lived branch, with one Compose project. | PR review and local checkout inventory |
| Keep one local test Postgres. Run e2e on the running test stack and remove per-run fixtures. | `just fast`, `just e2e <group>`, `TestE2ERunnerReusesStackAndRemovesFailedFixture` |
| Pin base images and reuse published CI images by digest. | Pin and CI build verification |
| Evidence comes from the named CI test on the reviewed revision. | Executed trace gate and CI links in each PR |
| On Windows, pass Docker paths through PowerShell and test in pinned Linux. | Windows-path and MSYS directory gates |
| Stop pasted credentials before chat delivery or persistence. Seal account delivery to cellinit. Keep plaintext out of worker files, container configuration and tool output. | `credentials-canary` and `TestSecretsAbsentFromDumpLogsInspectAndAnswer` |
| Require a human-confirmed credential address on the reviewed revision. Check it again during form submission and issuance. | `TestMockFormBasicAuthCredentialedCall` and `TestConnectorReadRefusesAChangedPeerBeforeLeasing` |
| Assert at an owned boundary with deadline-based waits. Keep a regression for each fix. | Test hygiene and fix-needs-test |
| A missing input or configuration is refused. | `TestMissingConfigRefused` and `TestStoreMissingDatabaseRefusesStartup` |
| Keep externally visible strings in both locale catalogs. | Locale catalog tests and review |
