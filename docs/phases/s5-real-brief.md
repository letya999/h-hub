# Phase S5 · Real integration evidence

## Scope

Exercise digest-pinned public MCP workers through Hermes and verify their
tool lists and revocation. Capture official registry responses by exact
version. Keep CLI, model-provider and registry checks separate from the
acceptance tests that run with worker network disabled. Exercise terminal
isolation and session durability on Linux.

The first local S4 checkpoint is ea08bd34e162cbbbcb1226f112be2711952cc5c4.
Conversation routing, runtime masks and the remaining writer moves still
require S4 work. S5 evidence does not close those criteria.

## Owners

Ownership base: ea08bd34e162cbbbcb1226f112be2711952cc5c4

| Kind | Item | Owner |
|---|---|---|
| concept | recipe catalog | tool-hub |
| concept | agent loop | harness-runtime |
| concept | worker generation | spawn-controller |

## Readiness

| Criterion | Named test or workflow | CI group |
|---|---|---|
| Public MCP inventory, real tool calls and revocation | TestReferenceMCPConnectors | connectors |
| Exact registry records and content digests | TestOfficialRegistrySnapshots | unit-db |
| Linux terminal confinement | TestTerminalConfinementDeniesKernelOperations | terminal |
| Kernel OOM leaves cellinit and a sibling session alive | TestTerminalOOMPreservesCellinitAndSibling | terminal |
| Shell state survives worker freeze and restart of tool-hub | TestFrozenTerminalSessionSurvivesToolHubRestart | terminal |
| CLIProxyAPI chat and live registry import | live.yml | live |

Pin the registry responses and OCI artifacts separately. Update a deferred
proof only after a passing CI job or a recorded owner decision. External
GitHub and GitLab calls require phase 18 egress.
