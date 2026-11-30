# Phase S5 · Real integration evidence

## Scope

Exercise digest-pinned public MCP workers through Hermes and verify their
tool lists and revocation. Capture official registry responses by exact
version. Keep CLI, model-provider and registry checks separate from the
acceptance tests that run with worker network disabled. Exercise terminal
isolation and session durability on Linux.

Before validating the upgrade on the running dev stack, move channel
conversation bindings to task-engine and preserve their existing IDs.
Keep the former tables available to the installer for the transfer.

## Owners

Ownership base: ea08bd34e162cbbbcb1226f112be2711952cc5c4

| Kind | Item | Owner |
|---|---|---|
| concept | recipe catalog | tool-hub |
| concept | agent loop | harness-runtime |
| concept | worker generation | spawn-controller |
| table | channel_conversations | task-engine |
| operation | task.ChannelConversation | task-engine |

## Readiness

| Criterion | Named test or workflow | CI group |
|---|---|---|
| Public MCP inventory, real tool calls and revocation | TestReferenceMCPConnectors | connectors |
| Exact registry records and content digests | TestOfficialRegistrySnapshots | unit-db |
| Existing conversation survives moving its channel binding | TestHermesConversationAfterRespawn | hermes |
| Linux terminal confinement | TestTerminalConfinementDeniesKernelOperations | terminal |
| Kernel OOM leaves cellinit and a sibling session alive | TestTerminalOOMPreservesCellinitAndSibling | terminal |
| Shell state survives worker freeze and restart of tool-hub | TestFrozenTerminalSessionSurvivesToolHubRestart | terminal |
| CLIProxyAPI chat and live registry import | live.yml | live |

Pin the registry responses and OCI artifacts separately. Update a deferred
proof only after a passing CI job or a recorded owner decision. External
GitHub and GitLab calls require phase 18 egress.
