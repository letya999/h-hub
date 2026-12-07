# Pitfalls and their checks

[Ownership](ownership.md) describes built and target placement.

| Rule | Check or evidence |
|---|---|
| Hermes owns the turn loop. Start the pinned upstream image through the adapter. | `TestHermesPinnedProcess` and `tools/hermes/verify-pin.sh` |
| Name the real component in each readiness criterion. Registry fixtures establish parsing. Connector acceptance uses real workers, broker and mock transport. | PR review, live checks and `TestConnectorLifecycle` |
| Only spawn-controller manages Docker. Tool-hub owns durable files and skill revisions. | `TestProductDockerSocketOnlySpawnController`, `TestSkillRevisionsAreScopedAndPinned` and mount checks |
| Only the adapter understands Hermes formats. | `TestWriteConfigTranslatesNeutralProjection` and placement review |
| Channel-hub is a transport adapter. Task-engine owns conversation bindings. | Ownership coverage and contract tests |
| Resolve unowned concepts before coding. Keep one rights decision, one owner predicate and one outbox dispatcher. | Ownership review, coverage and single-decision gate |
| Contracts hold wire types, clients and fakes. Move domain code to its owner. | Ownership review |
| Keep one effective passport digest and one grant catalog. | `TestUnknownLayerGrantIdentifiesSpace` and descriptor/capability gates |
| A declared operation is authority distinct from TCP reachability. | `TestServiceEdgeMatrix` and dead-edge gate |
| State transitions use the shared FSM. Uncertain effects require a decision. | `TestCASRace`, `TestKillUncertain` and FSM write gate |
| Reserve a connector slot before claiming a long build. Give long effects their own bounded claim and verify teardown. | `TestReviewedBuildReservesSlotBeforeSlowBuild` and `TestConnectorAmbiguousCleanupStaysIncomplete` |
| Record owner decisions on scope and proof in ADRs and release evidence with the reviewed revision. Compatibility cleanup follows the store ADR. | Docs budget, trace gate, CODEOWNERS and migration review |
| Work in one checkout per writer, on a short-lived branch, with one Compose project. | PR review and local checkout inventory |
| Keep one local test Postgres. Run e2e on the running test stack and remove per-run fixtures. | `just fast`, `just e2e <group>`, `TestE2ERunnerReusesStackAndRemovesFailedFixture` |
| Pin base images and reuse published CI images by digest. Evidence comes from the named CI test on the reviewed revision. | Pin verification, executed trace gate and CI links |
| On Windows, pass Docker paths through PowerShell and test in pinned Linux. | Windows-path and MSYS directory gates |
| Stop pasted credentials before chat delivery or persistence. Seal account delivery to cellinit. Keep plaintext out of worker files, container configuration and tool output. | `credentials-canary` and `TestSecretsAbsentFromDumpLogsInspectAndAnswer` |
| Require the current connectors.use grant and target selection for connector calls. | [TestToolsUseNeverAuthorizesConnectors](../services/tool-hub/internal/svc/connectors_registry_db_test.go#TestToolsUseNeverAuthorizesConnectors) |
| Default to write. Approve exact arguments per call. | [TestEffectDefaultsToWrite](../contracts/worker/mcp/client_test.go#TestEffectDefaultsToWrite), [TestConnectorWriteWaitsForOneExactApproval](../test/e2e/channel/connector_write_approval_test.go#TestConnectorWriteWaitsForOneExactApproval) |
| Require the control without credentials to fail for a credential-sensitive verification. | [TestVerifyRequiresCredentialSensitiveCall](../services/egress-gateway/internal/svc/connector_verify_test.go#TestVerifyRequiresCredentialSensitiveCall) |
| Bind a CONNECT lease to one call and enforce the IPv4 /20 and IPv6 /32 prefix bounds. | [TestLeaseRejectsWideCIDR](../contracts/egress/v1/proxy_lease_test.go#TestLeaseRejectsWideCIDR), [TestLeaseExpiresWithCall](../services/egress-gateway/internal/svc/proxy_test.go#TestLeaseExpiresWithCall) |
| Keep OAuth grant and refresh ownership in credential-broker. | [TestNoOAuthOutsideBroker](../tools/meta/meta_test.go#TestNoOAuthOutsideBroker) and depguard. Stage 7 removes the existing egress grant route. |
| Require a human-confirmed credential address on the reviewed revision. Check it again during form submission and issuance. | `TestMockFormBasicAuthCredentialedCall` and `TestConnectorReadRefusesAChangedPeerBeforeLeasing` |
| Assert at an owned boundary with deadline-based waits. Keep a regression for each fix and localize surfaced refusals in both catalogs. | Test hygiene, fix-needs-test and locale tests |
| Refuse missing input or configuration. | `TestMissingConfigRefused` and `TestStoreMissingDatabaseRefusesStartup` |
