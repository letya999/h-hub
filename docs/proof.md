# Proof register

This is the source for invariant IDs, their assigned phases and their
passing scenarios. Use the named test on the reviewed CI revision. A
proved test exercises both the working boundary and the required denial.
Record live and time-based evidence in phase 21. The phase plan records
prior assignments and the unscheduled persona consumer.

A requirement about an external component needs its pinned image or real
endpoint. Fixtures establish parsing. Deployment topology, trust boundaries
and negative cases are in ownership and the threat model.

| ID | Status | Owner | Scenario | Forbidden path that must be rejected |
| --- | --- | --- | --- | --- |
| `sys.harness-pinned` | proved | spawn-controller | [TestHermesPinnedProcess](../test/e2e/lifecycle/hermes_test.go#TestHermesPinnedProcess) | A tag without a digest or any substituted digest must be refused before launch. |
| `sys.harness-tool-list` | proved | harness-runtime | [TestHermesPassportTools](../test/e2e/lifecycle/hermes_test.go#TestHermesPassportTools) | A runtime with a missing or additional active tool must refuse to become ready. |
| `sys.tenant-isolation` | proved | channel-hub | [TestMockChannelThreeUsers](../test/e2e/channel/channel_test.go#TestMockChannelThreeUsers) | Owner A reads owner B's outbox. |
| `sys.forged-token` | proved | identity-hub | [TestMockChannelThreeUsers](../test/e2e/channel/channel_test.go#TestMockChannelThreeUsers) | A token signed by a foreign key reads an outbox. |
| `sys.secret-leak` | proved | identity-hub | [TestSecretsAbsentFromDumpLogsInspectAndAnswer](../test/e2e/lifecycle/seal_test.go#TestSecretsAbsentFromDumpLogsInspectAndAnswer), [TestTelegramSecretBodyNotStored](../services/channel-hub/internal/svc/secret_db_test.go#TestTelegramSecretBodyNotStored) | A sealed key opened for the wrong purpose must fail; an intercepted secret must not persist in intake. |
| `sys.kill-uncertain` | proved | task-engine | [TestKillUncertain](../test/e2e/lifecycle/e2e_test.go#TestKillUncertain) | Killed work must refuse blind retry. |
| `sys.store-missing` | proved | task-engine | [TestStoreMissingDatabaseRefusesStartup](../test/e2e/lifecycle/store_missing_test.go#TestStoreMissingDatabaseRefusesStartup) | A service with a missing database must refuse startup. |
| `sys.stack-restart` | proved | channel-hub | [TestStackRestart](../test/e2e/disrupt/stack_restart_test.go#TestStackRestart) | A settled job must refuse cancellation after restart. |
| `sys.late-receipt` | proved | task-engine | [TestLateReceiptRecordedWithoutReopening](../services/task-engine/internal/svc/late_receipt_db_test.go#TestLateReceiptRecordedWithoutReopening) | A late receipt must not reopen settled work. |
| `sys.owner-request-single-use` | proved | tool-hub | [TestOwnerAnswerSingleUse](../test/e2e/channel/ownerreq_proof_test.go#TestOwnerAnswerSingleUse) | A second answer to an already answered request must be refused. |
| `sys.task-admission-owner-ceiling` | proved | task-engine | [TestOwnerAdmissionCeiling](../services/task-engine/internal/svc/admission_db_test.go#TestOwnerAdmissionCeiling) | The thirty-second live job for one owner must be admitted and the next distinct job refused until a slot settles. |
| `sys.owner-request-timeout` | proved | tool-hub | [TestOwnerRequestExpiry](../test/e2e/channel/ownerreq_proof_test.go#TestOwnerRequestExpiry) | An answer after the request expiry must be refused. |
| `sys.owner-request-self-answer` | proved | tool-hub | [TestOwnerRequestSelfAnswer](../test/e2e/channel/ownerreq_proof_test.go#TestOwnerRequestSelfAnswer) | A run token answering a request must be refused. |
| `sys.seam-onesided` | deferred:19 | tool-hub for owner requests | [TestFinishedJobRetractsUnreportedRequests](../test/e2e/channel/ownerreq_proof_test.go#TestFinishedJobRetractsUnreportedRequests), [TestOwnerAnswerSingleUse](../test/e2e/channel/ownerreq_proof_test.go#TestOwnerAnswerSingleUse) | An adapter must not implement both sides of a seam. |
| `sys.sweep-lag` | proved | task-engine | [TestSweepLagOperatorAlert](../test/e2e/lifecycle/sweep_lag_test.go#TestSweepLagOperatorAlert) | An operator token must be refused when forging a service alert. |
| `sys.wedge-unblock` | proved | task-engine and spawn-controller | [TestHubctlUnblocksJobAndRuntime](../test/e2e/lifecycle/wedge_unblock_test.go#TestHubctlUnblocksJobAndRuntime) | A foreign owner must be refused when draining another runtime. |
| `sys.schema-version` | proved | spawn-controller | [TestSpecSchemaVersion](../services/spawn-controller/internal/svc/spec_test.go#TestSpecSchemaVersion) | A future runtime spec version must be refused. |
| `sys.worker-intent` | proved | spawn-controller | [TestWorkerClaimAndDestroy](../test/e2e/lifecycle/worker_test.go#TestWorkerClaimAndDestroy) | A worker without a recorded intent must not start. |
| `sys.space-no-db` | proved | spawn-controller | [TestWorkerClaimAndDestroy](../test/e2e/lifecycle/worker_test.go#TestWorkerClaimAndDestroy) | A worker must not receive database credentials. |
| `sys.seal-at-rest` | proved | credential-broker | [TestSecretsAbsentFromDumpLogsInspectAndAnswer](../test/e2e/lifecycle/seal_test.go#TestSecretsAbsentFromDumpLogsInspectAndAnswer) | A broker-held secret value is recovered from its volume dump, service logs, inspect output or a Postgres dump. |
| `sys.watchdog-stale` | proved | spawn-controller and channel-hub | [TestStaleSpawnTickRefusesHealth](../test/e2e/lifecycle/watchdog_stale_test.go#TestStaleSpawnTickRefusesHealth) | A frozen tick must refuse health; an unauthenticated status read must fail. |
| `sys.service-edge` | proved | identity-hub | [TestMockChannelThreeUsers](../test/e2e/channel/channel_test.go#TestMockChannelThreeUsers) | A token for Inject must be refused at ReadOutbox. |
| `sys.worker-tenant` | proved | spawn-controller | [TestWorkerClaimAndDestroy](../test/e2e/lifecycle/worker_test.go#TestWorkerClaimAndDestroy) | A worker must refuse another tenant's context. |
| `sys.worker-stop-confirmed` | proved | spawn-controller | [TestWorkerStopQuarantine](../test/e2e/lifecycle/worker_quarantine_test.go#TestWorkerStopQuarantine), [TestWorkerIntentLeaseAndQuarantine](../services/spawn-controller/internal/svc/worker_db_test.go#TestWorkerIntentLeaseAndQuarantine) | A stop request must not report success before worker exit. |
| `sys.package-build` | deferred:18 | package builder absent | — | An unapproved package must not build. |
| `sys.recipe-hosts` | deferred:18 | recipe host owner absent | — | A recipe must not access an undeclared host. |
| `sys.model-usage` | proved | model-gateway | [TestGatewayAccountsSpend](../test/e2e/channel/model_test.go#TestGatewayAccountsSpend) | A Complete call without a run token must be refused before any accounting. |
| `sys.model-quota` | proved | model-gateway | [TestDailyQuotaRefusal](../test/e2e/channel/model_test.go#TestDailyQuotaRefusal) | A request over the daily ceiling must be refused, not served. |
| `sys.model-route` | proved | model-gateway and spawn-controller | [TestModelChannelCommands](../test/e2e/channel/model_test.go#TestModelChannelCommands), [TestPlatformLayerHonestVision](../services/spawn-controller/internal/svc/spec_test.go#TestPlatformLayerHonestVision) | A route outside the passport's declared routes must be refused; a declared one applies without restart; a declared capability (vision) must hold at the upstream. |
| `sys.space-egress` | proved | spawn-controller | [TestSpaceTCPMatchesDescriptorMatrix](../test/e2e/channel/model_test.go#TestSpaceTCPMatchesDescriptorMatrix) | A space runtime must reach only declared space-bridge peers and no database or unrelated control service. |
| `sys.passport-narrow` | proved | spawn-controller | [TestPassportNarrowRefusal](../test/e2e/lifecycle/passport_test.go#TestPassportNarrowRefusal) | A lower layer widening a leaf must be refused. |
| `sys.passport-activate` | proved | spawn-controller | [TestPassportConfirmStaleRefused](../test/e2e/lifecycle/passport_test.go#TestPassportConfirmStaleRefused) | Confirm on a changed candidate must be refused. |
| `sys.passport-live` | proved | spawn-controller and model-gateway | [TestPassportLiveAppliesWithoutRestart](../test/e2e/lifecycle/passport_test.go#TestPassportLiveAppliesWithoutRestart) | A live leaf must apply without restarting the runtime. |
| `sys.passport-respawn` | proved | spawn-controller | [TestPassportRespawnRestartsRuntime](../test/e2e/lifecycle/passport_test.go#TestPassportRespawnRestartsRuntime) | A respawn leaf must restart the runtime. |
| `sys.passport-recreate` | proved | spawn-controller | [TestPassportRecreateRebuildsWorld](../test/e2e/lifecycle/passport_test.go#TestPassportRecreateRebuildsWorld) | A recreate leaf must rebuild the space world. |
| `sys.passport-rollback` | proved | spawn-controller | [TestPassportRollbackRestoresDigest](../test/e2e/lifecycle/passport_test.go#TestPassportRollbackRestoresDigest) | Rollback to a digest that fails revalidation must be refused. |
| `sys.passport-explain` | proved | spawn-controller | [TestPassportLiveAppliesWithoutRestart](../test/e2e/lifecycle/passport_test.go#TestPassportLiveAppliesWithoutRestart) | A leaf without layer attribution must not appear in explain. |
| `sys.grant-revocation` | proved | tool-hub | [TestGrantRevocation](../test/e2e/capability/capability_test.go#TestGrantRevocation) | A call on a revoked grant must be refused on the next call. |
| `cap.tools.use` | proved | tool-hub | [TestCapabilityTriples](../test/e2e/capability/capability_test.go#TestCapabilityTriples) | A call without the tools.use grant must be refused and the tool absent from the projection. |
| `cap.config.edit_own` | proved | tool-hub | [TestWorkspaceFileAccess](../test/e2e/channel/workspace_test.go#TestWorkspaceFileAccess) | A call without the config.edit_own grant must be refused and the tool absent from the projection. |
| `cap.connectors.manage` | proved | tool-hub | [TestConnectorLifecycle](../test/e2e/channel/connectors_test.go#TestConnectorLifecycle) | Connector search, onboarding, invocation and deletion require the connectors.manage grant; ungranted tools are absent rather than callable. |
| `cap.gitlab.read` | proved | tool-hub | [TestLocalOCIExecutorsUseReviewedTools](../test/e2e/channel/oci_test.go#TestLocalOCIExecutorsUseReviewedTools) | A local GitLab CLI call needs the selected recipe and its grant. |
| `cap.terminal.exec` | proved | tool-hub | [TestTerminalExecInWorkspace](../test/e2e/channel/terminal_test.go#TestTerminalExecInWorkspace) | Bounded execution requires the terminal.exec grant and the terminal toolset selection. |
| `cap.skills.read` | proved | tool-hub | [TestSkillsLiveCatalog](../test/e2e/channel/skills_test.go#TestSkillsLiveCatalog) | Revoking skill reading denies activation. |
| `cap.persona.edit_own` | deferred:unscheduled | tool-hub | — | Persona editing must have its own consumer and grant check. |
| `cap.skills.edit_own` | proved | tool-hub | [TestSkillsLiveCatalog](../test/e2e/channel/skills_test.go#TestSkillsLiveCatalog) | Persona and workspace grants do not authorize editing skills. |
| `cap.skills.use_credentials` | proved | spawn-controller | [TestSkillExecutionCredentials](../test/e2e/channel/skill_execution_test.go#TestSkillExecutionCredentials) | A bound credential reaches only the reviewed skill script in the worker. |
| `adr.agent-skills.live-publication` | proved | tool-hub | [TestSkillsLiveCatalog](../test/e2e/channel/skills_test.go#TestSkillsLiveCatalog) | Publication must not require replacing the runtime or conversation. |
| `adr.agent-skills.scoped-credential` | proved | spawn-controller | [TestSkillExecutionCredentials](../test/e2e/channel/skill_execution_test.go#TestSkillExecutionCredentials) | A script credential must not leak into tool output. |
| `sys.skill-showcase` | proved | tool-hub | [TestSkillsLiveCatalog](../test/e2e/channel/skills_test.go#TestSkillsLiveCatalog) | A runtime cannot write to the published skill workspace. |
| `sys.skill-scan` | proved | tool-hub | [TestSkillsLiveCatalog](../test/e2e/channel/skills_test.go#TestSkillsLiveCatalog) | A skill write refused by the scanner must leave the prior content intact. |
| `sys.skill-catalog` | proved | tool-hub | [TestSkillsLiveCatalog](../test/e2e/channel/skills_test.go#TestSkillsLiveCatalog) | An existing session can find and activate a newly published skill without replacing the runtime. |
| `cap.workspace.read` | proved | tool-hub | [TestWorkspaceFileAccess](../test/e2e/channel/workspace_test.go#TestWorkspaceFileAccess) | A call without the workspace.read grant must be refused and the tool absent from the projection. |
| `cap.workspace.write` | proved | tool-hub | [TestWorkspaceFileAccess](../test/e2e/channel/workspace_test.go#TestWorkspaceFileAccess) | A call without the workspace.write grant must be refused and the tool absent from the projection. |
| `cap.memory.capture` | deferred:17 | tool-hub | — | A call without the memory.capture grant must be refused and the tool absent from the projection. |
| `cap.memory.search` | deferred:17 | tool-hub | — | A call without the memory.search grant must be refused and the tool absent from the projection. |
| `cap.memory.propose` | deferred:17 | tool-hub | — | A call without the memory.propose grant must be refused and the tool absent from the projection. |
| `adr.fsm.cas-version` | proved | shared/fsm | [TestCASRace](../shared/fsm/fsm_db_test.go#TestCASRace) | A transition with a stale version must be refused. |
| `adr.fsm.history-same-tx` | proved | shared/fsm | [TestRollbackLeavesNothing](../shared/fsm/fsm_db_test.go#TestRollbackLeavesNothing) | A transition on a machine whose writes rolled back must be refused. |
| `adr.fsm.outbox-same-tx` | proved | shared/fsm | [TestRollbackLeavesNothing](../shared/fsm/fsm_db_test.go#TestRollbackLeavesNothing) | A transition on a machine whose writes rolled back must be refused. |
| `adr.fsm.deadline-nonfinal` | proved | shared/fsm | [TestDeadlineSweep](../shared/fsm/fsm_db_test.go#TestDeadlineSweep) | A transition on a machine that reached a final state must be refused. |
| `adr.fsm.sweep-reread` | proved | shared/fsm | [TestSweepSkipsMovedOn](../shared/fsm/fsm_db_test.go#TestSweepSkipsMovedOn) | A stale sweep candidate must be refused after state change. |
| `adr.fsm.lease-atomic` | proved | shared/fsm | [TestLeaseContention](../shared/fsm/fsm_db_test.go#TestLeaseContention) | A competing lease holder must be refused. |
| `adr.fsm.single-sweeper` | proved | shared/fsm | [TestLeaseContention](../shared/fsm/fsm_db_test.go#TestLeaseContention) | A second sweeper must not claim the same lease. |
| `adr.secrets-at-rest.gcm-aad` | proved | shared/seal | [TestWrongPurposeOrKidFails](../shared/seal/seal_test.go#TestWrongPurposeOrKidFails) | A ciphertext opened with wrong purpose or key ID must fail. |
| `adr.secrets-at-rest.no-plaintext` | proved | shared/seal | [TestNoPlaintextLeak](../shared/seal/seal_test.go#TestNoPlaintextLeak) | A sealed value must not reveal plaintext bytes. |
| `adr.secrets-at-rest.kek-file` | proved | shared/seal | [TestLoadRejectsBadLen](../shared/seal/seal_test.go#TestLoadRejectsBadLen) | A malformed KEK file must be refused. |
| `adr.store.single-driver` | deferred:14c | shared/store | — | A second SQL driver import must fail the dependency gate. |
| `adr.store.numbered-sql` | proved | shared/store | [TestReadMigrationsRejects](../shared/store/migrate_test.go#TestReadMigrationsRejects) | Duplicate or malformed migration numbers must be refused. |
| `adr.store.advisory-lock` | proved | shared/store | [TestMigrateApplyAndIdempotent](../shared/store/store_db_test.go#TestMigrateApplyAndIdempotent) | A second apply of an already-recorded migration must be refused. |
| `adr.store.n-minus-one` | deferred:14c | shared/store | [TestMigrateReadsNewerDatabase](../shared/store/store_db_test.go#TestMigrateReadsNewerDatabase) | The published previous binary must not reject an additive next schema. |
| `adr.harness-admit.unknown-run-refused` | proved | harness-runtime | [TestCancelUnknownRun](../services/harness-runtime/internal/svc/svc_test.go#TestCancelUnknownRun) | Cancellation of an unknown run must be refused. |
| `adr.harness-admit.config-readonly` | proved | harness-runtime | [TestSpaceNoDB](../test/e2e/lifecycle/e2e_test.go#TestSpaceNoDB) | A runtime must not write the mounted config. |
| `adr.service-edges.forged-rejected` | proved | identity-hub | [TestForgedToken](../test/e2e/lifecycle/e2e_test.go#TestForgedToken) | A forged token must be refused. |
| `adr.service-edges.edge-required` | proved | identity-hub | [TestServiceEdgeMatrix](../test/e2e/lifecycle/service_edge_matrix_test.go#TestServiceEdgeMatrix) | An undeclared service operation must be refused even with a valid service token. |
| `adr.service-edges.rendered-table` | proved | keydist | [TestRenderEdges](../cmd/keydist/main_test.go#TestRenderEdges) | An absent descriptor edge must not render a grant. |
| `adr.service-edges.operator-audited` | proved | identity-hub | [TestActAsBindsAndAudits](../services/identity-hub/internal/svc/act_as_db_test.go#TestActAsBindsAndAudits) | An operator acting as a foreign owner must be refused. |
| `adr.spawn-runtime.intent-first` | deferred:14c | spawn-controller | [TestRuntimeIntent](../test/e2e/lifecycle/e2e_test.go#TestRuntimeIntent) | A runtime without a registered intent must be refused at creation. |
| `adr.spawn-runtime.space-no-db` | proved | spawn-controller | [TestSpaceNoDB](../test/e2e/lifecycle/e2e_test.go#TestSpaceNoDB) | Runtime database access must be refused. |
| `adr.spawn-runtime.digest-pins-image` | proved | spawn-controller | [TestSpecDigestBindsImage](../services/spawn-controller/internal/svc/spec_test.go#TestSpecDigestBindsImage) | Runtime creation with a changed image must be refused. |
| `adr.task-jobs.kill-to-uncertain` | proved | task-engine | [TestKillUncertain](../test/e2e/lifecycle/e2e_test.go#TestKillUncertain) | Killed work must refuse automatic retry. |
| `adr.task-jobs.tenant-isolation` | proved | task-engine | [TestJobToAnswer](../test/e2e/lifecycle/e2e_test.go#TestJobToAnswer) | Owner A must be refused when reading owner B's job. |
| `adr.task-jobs.restart-durable` | proved | task-engine | [TestStackRestart](../test/e2e/disrupt/stack_restart_test.go#TestStackRestart) | A settled job must refuse a second cancellation after restart. |
| `adr.task-jobs.run-unique` | proved | task-engine | [TestRunClaimUnique](../services/task-engine/internal/svc/run_claim_db_test.go#TestRunClaimUnique) | A second claim of the same run must be refused. |
| `adr.model-gateway.reserve-conditional` | proved | model-gateway | [TestParallelReservesCannotOverflow](../services/model-gateway/internal/svc/store_db_test.go#TestParallelReservesCannotOverflow) | A reservation over a ceiling, raced or not, must be refused. |
| `adr.model-gateway.measured-or-estimate` | proved | model-gateway | [TestEstimateChargedWhenUnmeasured](../services/model-gateway/internal/svc/store_db_test.go#TestEstimateChargedWhenUnmeasured) | A settle without a matching reservation must be refused. |
| `adr.model-gateway.route-key-lease` | proved | model-gateway | [TestRouteKeyLeasesFromBroker](../services/model-gateway/internal/svc/upstream_test.go#TestRouteKeyLeasesFromBroker) | A route credential comes only as a broker lease; a value in env, spec or files, or an unknown ref, must be refused. |
| `adr.model-gateway.spec-per-call` | proved | model-gateway | [TestModelChannelCommands](../test/e2e/channel/model_test.go#TestModelChannelCommands) | A route the effective passport does not declare must be refused before any upstream call. |
| `adr.model-gateway.run-token-bound` | proved | model-gateway | [TestForgedRunTokenRefused](../test/e2e/channel/model_test.go#TestForgedRunTokenRefused) | A Complete call without a valid run token must be refused. |
| `adr.terminal-hardening.landlock-confined` | deferred:14c | spawn-controller | — | Writes outside the workspace and reads of `/run/hhub` must fail with EACCES from inside real bash and a compiled Go binary. |
| `adr.terminal-hardening.seccomp-confined` | deferred:14c | spawn-controller | — | ptrace, unshare and mount inside the worker must fail with EPERM. |
| `adr.terminal-hardening.no-network` | deferred:14c | spawn-controller | — | TCP, UDP and DNS to any host from inside the worker must fail with ENETUNREACH. |
| `adr.terminal-hardening.oom-priority` | deferred:14c | spawn-controller | — | A greedy child must die while cellinit and a sibling session survive. |
| `adr.terminal-hardening.session-durable` | deferred:14c | tool-hub | — | Session state must survive a freeze and a tool-hub restart. |
| `adr.effective-passports.schema-ceiling` | proved | spawn-controller | [TestSpecSchemaVersion](../services/spawn-controller/internal/svc/spec_test.go#TestSpecSchemaVersion) | The reader refuses an effective spec with a schema version above its supported ceiling. |
| `adr.capability-admission.known-grant` | proved | spawn-controller | [TestUnknownLayerGrantIdentifiesSpace](../services/spawn-controller/internal/svc/spec_test.go#TestUnknownLayerGrantIdentifiesSpace) | Compilation rejects an unknown layer grant and identifies the affected space and capability. |
| `adr.agent-tool-contract.shape-parity` | deferred:14c | tool-hub | — | The model schema must reject a terminal request supplying both command forms, as its executor does. |
| `adr.harness-boundary.adapter-ownership` | proved | harness-runtime | [TestHermesPassportTools](../test/e2e/lifecycle/hermes_test.go#TestHermesPassportTools) | A harness-specific config or inventory change must have one adapter owner and pass a real pinned-process projection check. |
| `adr.domain-ownership.single-writer` | deferred:14c | tool-hub, harness-runtime, spawn-controller and credential-broker | — | A direct write or storage mount outside the owning service must be refused in CI or at service startup. |
| `adr.space-ownership.workspace-survives-restore` | deferred:14c | tool-hub and spawn-controller | — | A file written before cutover must survive config regeneration, runtime replacement and restore into fresh volumes. |
| `adr.terminal-execution.bounded-continuation` | deferred:14c | tool-hub and cellinit | — | Chunked output beyond the ring capacity must stay within the byte budget and a resumed read must report every skipped range. |
| `adr.workspace-scripts.worker-replacement` | deferred:14c | spawn-controller and tool-hub | — | Replacing a terminal worker must preserve workspace sources and expose the documented lifetime of its binaries and compiler caches. |
| `adr.worker-lifecycle.freeze-only-idle` | deferred:14c | spawn-controller | — | A quiet but active command must finish across the freeze interval. An idle session must wake in its original generation. |
| `adr.skill-cutover.post-write-recovery` | deferred:14c | tool-hub | — | After the first post-cutover edit, recovery must retain that revision, its source choice and exactly one pending or completed publication. |
| `adr.broker-leases.reference-scope` | deferred:21 | credential-broker | — | A service approved for one installation credential must be refused a different service's credential even when both use the Acquire operation. |
| `adr.release-recovery.consistent-release` | deferred:14c | installation operator and service owners | — | A failed mixed-version upgrade must recover all participating pins and preserve the workspace, session and skill writes at the declared restore point. |
| `adr.deployment-topology.wiring-agrees` | deferred:14c | installation renderer | — | A changed deployment endpoint or mount must reach service startup and restore together. An undeclared operation must remain denied even on a reachable peer. |
| `adr.service-key-lifecycle.proof-freshness` | deferred:14c | identity-hub | — | An old issuance proof must remain unusable after its original nonce record has aged out. |
| `adr.owner-requests.inspectable-action` | deferred:14c | tool-hub | — | Two materially different approved actions must be distinguishable to the human before either is authorized. |
| `adr.channel-delivery.terminal-progress` | proved | channel-hub | [TestTelegramSuccessLeavesOnePlainAnswer](../services/channel-hub/internal/svc/telegram_reply_db_test.go#TestTelegramSuccessLeavesOnePlainAnswer) | Restart and delayed status delivery must preserve the final answer in the correct topic and recipient language. |
| `adr.principal-scope.disabled-inflight` | deferred:21 | identity-hub and task-engine | — | Disabling a principal must yield the documented disposition for a previously issued token, dispatched run and pending approval. |
| `adr.operation-replay.workspace-replay` | deferred:14c | tool-hub | — | A retried workspace mutation must return the first outcome for an identical key and refuse changed input under that key. |
| `adr.audit-events.retention-boundary` | deferred:21 | service owning each record | — | Retention must remove eligible expired records without erasing evidence needed for an active operation or its promised replay window. |
| `adr.orphan-janitor.installation-scope` | deferred:21 | spawn-controller and installation tooling | — | Cleanup must preserve a foreign installation's unreferenced resources and a newly created local object inside its creation grace period. |
| `adr.memory-authority.confirmed-revision` | deferred:17 | memory-hub | — | A refused, expired or stale proposal must not change the vault or appear as an approved memory. |
| `adr.persona-authority.own-document` | deferred:unscheduled | future persona writer | — | A caller without the dedicated persona grant must be refused even if it can edit workspace files or skills. |
| `adr.package-hosts.reviewed-build` | deferred:18 | spawn-controller and egress-gateway | — | An unreviewed or changed package lock must never produce a runnable approved worker generation. |
| `adr.ingress-ownership.paired-form` | deferred:19 | credential-broker and ingress-gateway | — | A public form URL without the matched, unexpired verified-channel pairing must not authorize a secret write. |
