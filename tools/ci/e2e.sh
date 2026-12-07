#!/bin/sh
set -eu

control='^(Test(ForgedRunTokenRefused|OwnerApprovalOutcomes|OwnerRequestSelfAnswer|OwnerAnswerSingleUse|OwnerRequestExpiry|ForgedToken|ServiceEdge|MissingConfigRefused|OperatorAlert|OrphanRuntimeRemoved|OrphanWorkerRemoved|PassportNarrowRefusal|PassportConfirmStaleRefused|PassportRollbackRestoresDigest|StoreMissingDatabaseRefusesStartup|StaleSpawnTickRefusesHealth|SweepLagOperatorAlert|ProductDockerSocketOnlySpawnController|SkillRevisionsAreScopedAndPinned))$'
frozen='^TestFrozenTerminalSessionSurvivesToolHubRestart$'
terminal="^(Test(CellinitBootInDocker|WorkerFreezeOnlyIdle|WorkerStopQuarantine|TerminalExecInWorkspace|TerminalOwnerApprovalMatrix|TerminalConfinementDeniesKernelOperations|TerminalOOMPreservesCellinitAndSibling))$|$frozen"
cold_worker='^TestWorkerClaimAndDestroy$'
connector_plane='^TestLeasedConnectorWorkerReachesOnlyTheProxy$'
connectors='^Test(ConnectorLifecycle|ConnectorBatchRemoval|LocalOCIExecutorsUseReviewedTools|ReferenceMCPConnectors|PublishedRecipeServesTwoOwners|MockForm(ApprovalToCredentialedCall|BasicAuthCredentialedCall))$'
public_catalog='^Test((CatalogLink|DockerCatalog)ConnectsInSameConversation|PostmanOCIUnsealsCredentialInCellinit)$'
package_lock='^Test(PackageBuildRequiresReviewedLock|GitPackageBuildsAndRunsThePinnedSource)$'
remote_mcp='^TestRemoteMCP(ChecksCurrentReview|OAuthReviewsLoginInSameConversation|SmitheryConnectsInSameConversation|RequestsDeclaredCredentials)$'
connector_transports='^Test(LegacySSEConnectorUsesReviewedTransport|MCPBBuildsAndRunsReviewedBundle|RemoteInventoryChangeWithdrawsTheConnector|ConnectorWriteWaitsForOneExactApproval)$'
ssh='^TestReviewedSSHUsesUserKeyAtPinnedPeer$'
cli='^Test(ReviewedCLI(BindsOnlyDeclaredWorkerArguments|ReadsGitThroughApprovedPeer)|TrustedCLIUsesApprovedCredentialFile)$'
web_search='^TestWebSearchUsesTheInstalledProvider$'
recipe_evidence='^TestConnectorReview(RejectsMissingOrChangedEvidence|DoesNotRequireModelDraft|RefusesCredentialWithoutReviewedProbe)$'
keyring_accounts='^TestConnectorAccountsSurviveIndependentRevocation$'
keyring_intake='^TestMockForm(ApprovalToCredentialedCall|BasicAuthCredentialedCall)$'
public_form='^Test(Public(TelegramFormReachesOnlyTheReviewedOCIPeer|BrowserDenialReissuesOnlyAfterChatApproval)|PrivateChatCanRejectVerifiedFirstAccount)$'
connector_onboarding='^TestRegisteredProviderOnboardingCompletesOAuthAndDevice$'
canary='^TestCredentialCanary(StopsSecretPastedIntoChat|BlocksPairingAttemptLimit)$'
credentials_canary="$canary|^Test(MockForm(ApprovalToCredentialedCall|BasicAuthCredentialedCall)|PublicBrowserDenialReissuesOnlyAfterChatApproval|ReviewedCLIReadsGitThroughApprovedPeer)$"
keyring_restore='^TestRestoreDrillReconcilesLiveKeyringBindings$'
keyring_application='^Test(ReviewedCLIReadsGitThroughApprovedPeer|TrustedCLIUsesApprovedCredentialFile)$'
memory='^Test(Memory|PinnedHermesIgnoresNativeMemory)'
owned="$control|$terminal|$connectors|$connector_plane|$cold_worker|$public_catalog|$package_lock|$remote_mcp|$connector_transports|$ssh|$cli|$web_search|$recipe_evidence|$keyring_accounts|$keyring_application|$public_form|$keyring_restore|$connector_onboarding|$credentials_canary"
channel_first='^Test(WarmHermesChannel|MockChannelThreeUsers|HermesConversationAfterRespawn|HermesOverlappingSessionsAndOwners|WorkspaceFileAccess|GatewayAccountsSpend|SkillExecutionCredentials)$'
channel=./test/e2e/channel
lifecycle=./test/e2e/lifecycle

group=${1:?specify an e2e group}
shift
mode=run
if [ "${1:-}" = --list ]; then
    mode=list
    shift
fi
include='^Test'
exclude='^$'
case "$group" in
    control) include=$control; set -- "$@" "$channel" "$lifecycle" ;;
    hermes) exclude=$owned; set -- "$@" "$channel" "$lifecycle" ./test/e2e/capability ;;
    hermes-channel-a) include=$channel_first; set -- "$@" "$channel" ;;
    hermes-channel-b) exclude="$owned|$channel_first"; set -- "$@" "$channel" ;;
    hermes-core) exclude=$owned; set -- "$@" "$lifecycle" ./test/e2e/capability ;;
    terminal) include=$terminal; set -- "$@" "$channel" "$lifecycle" ./services/spawn-controller/internal/backend ./test/e2e/disrupt ;;
    worker-start) include=$cold_worker; set -- "$@" "$lifecycle" ;;
    connectors) include="$connectors|$connector_plane|$canary"; set -- "$@" "$channel" "$lifecycle" ;;
    connector-plane) include=$connector_plane; set -- "$@" "$lifecycle" ;;
    public-catalog|public_catalog) include=$public_catalog; set -- "$@" "$channel" "$lifecycle" ;;
    package-lock) include=$package_lock; set -- "$@" "$channel" ;;
    remote-mcp) include=$remote_mcp; set -- "$@" "$channel" ;;
    connector-transports) include=$connector_transports; set -- "$@" "$channel" ;;
    ssh) include=$ssh; set -- "$@" "$channel" ;;
    cli) include=$cli; set -- "$@" "$channel" ;;
    web-search) include=$web_search; set -- "$@" "$channel" ;;
    recipe-evidence) include=$recipe_evidence; set -- "$@" "$channel" ;;
    keyring-accounts) include=$keyring_accounts; set -- "$@" "$channel" ;;
    keyring-intake) include=$keyring_intake; set -- "$@" "$channel" ;;
    public-form) include=$public_form; set -- "$@" "$channel" ;;
    connector-onboarding) include=$connector_onboarding; set -- "$@" "$channel" ;;
    credentials-canary) include=$credentials_canary; set -- "$@" "$channel" ;;
    keyring-restore) include=$keyring_restore; set -- "$@" "$channel" ;;
    keyring-application) include=$keyring_application; set -- "$@" "$channel" ;;
    keyring-sources) exec sh tools/ci/keyring-sources.sh "$mode" ;;
    form-hpke)
        if [ "$mode" = list ]; then printf '%s\n' TestBrowserHPKEOpensInGo; exit 0; fi
        exec sh tools/ci/form-hpke.sh ;;
    memory) include=$memory; set -- "$@" "$channel" ./test/e2e/disrupt ;;
    disrupt) exclude=$frozen; set -- "$@" ./test/e2e/disrupt ;;
    load) exec sh tools/ci/test.sh -tags hhube2e,hhubload -count=1 -parallel 2 -timeout 10m -run '^TestThreeUserLoad$' "$channel" ;;
    *) echo "unknown e2e group: $group" >&2; exit 2 ;;
esac

if [ "$mode" = list ]; then
    tests=$(go test -tags hhube2e -list "$include" "$@")
    printf '%s\n' "$tests" | grep -E '^Test' | grep -Ev "$exclude"
    exit
fi
limit=6m
if [ "$group" = hermes ]; then limit=10m; fi
parallel=2
if [ "$group" = connectors ] || [ "$group" = hermes-channel-b ]; then parallel=4; fi
set -- -tags hhube2e -count=1 -parallel "$parallel" -timeout "$limit" -run "$include" -skip "$exclude" "$@"
case "$group" in
    terminal|memory) set -- -p 1 "$@" ;;
esac
if [ "$group" = terminal ] && [ -z "${HHUB_TEST_REPORT:-}" ]; then
    sh tools/ci/test.sh "$@"
    exec sh tools/ci/e2e.sh worker-start
fi
exec sh tools/ci/test.sh "$@"
