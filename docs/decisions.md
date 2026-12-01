# Owner decisions

Product scope is in [vision](vision.md), placement in [ownership](ownership.md)
and executed evidence in [proof](proof.md). The date records the decision,
even where implementation still has a target status.

| Date | Decision |
|---|---|
| 2026-11-30 | Accept 14b interactive terminal work, including PTY, REPL, long commands, freeze/reclaim and the four toolchains. SSH shell and tunnel remain deferred. |
| 2026-11-30 | Tool-hub owns the MCP/CLI recipe catalog in its database. One recipe name and version always resolves to one digest. |
| 2026-11-30 | Channel-hub owns channel-specific intake, rendering and delivery. Task-engine owns conversation bindings by channel, chat and topic. |
| 2026-11-30 | Use one protected main, one short phase branch and one checkout per writer. Merge by PR and retire the phase branch afterward. |
| 2026-11-30 | Run live model, registry and credentialed integrations on dispatch and nightly. |
| 2026-11-30 | Before v0.1.0, schema rewrites and squashes are permitted. Remove rehearsed transfers and N−1 checks in S3/S4. Reintroduce release compatibility when real data is accepted. |
| 2026-11-30 | Require green CI and independent review on each phase revision. Fixtures establish parsing. External acceptance uses the named real image, server or binary. Time and live users belong to phase 21. |
| 2026-11-30 | This repository owns current and target placement, vision, rules and proof. The design archive is historical input. |
| 2026-12-01 | For the S5 release, accept the passing official registry comparison and the Devin conversation and connector call through CLIProxyAPI on the development installation. The hosted live workflow stays scheduled and awaits dedicated credentials. |

## Architecture decisions

| Date | Record | Decision |
|---|---|---|
| 2026-11-22 | `fsm` | State changes use one CAS transaction, history, outbox and deadline. |
| 2026-11-22 | `secrets-at-rest` | Seal with AES-GCM and bound AAD. Keep the KEK outside service data volumes. |
| 2026-11-22 | `store` | Use one Postgres driver and numbered embedded migrations. Release compatibility begins when real data exists. |
| 2026-11-23 | `harness-admit` | Admit authenticated runs in memory. Render runtime inputs outside the model process. |
| 2026-11-23 | `model-gateway` | Route models in one gateway and reserve quota before dispatch. Reconcile measured spend or a conservative estimate. |
| 2026-11-23 | `service-edges` | Authenticate by signed tokens and declared descriptor operations. Audit operator delegation. |
| 2026-11-23 | `spawn-runtime` | Commit an intent before Docker creation and bind the runtime to an effective digest and pinned image. |
| 2026-11-23 | `task-jobs` | Keep durable job/run machines. Uncertain outcomes require an owner or operator decision. |
| 2026-11-27 | `agent-skills` | Package skills with immutable revisions and reviewed resource references. Tool-hub owns the registry after the transfer. |
| 2026-11-27 | `agent-tool-contract` | Model tools expose bounded user actions with schemas that agree with their executors. |
| 2026-11-27 | `audit-events` | The deciding service records evidence and enforces its own retention boundary. |
| 2026-11-27 | `broker-leases` | The broker issues narrow, short-lived references to declared consumers. |
| 2026-11-27 | `capability-admission` | Unconditional grants and executor selection are separate. Tool-hub owns admission. |
| 2026-11-27 | `channel-delivery` | Deliver to the bound channel address and preserve final-answer receipts across retries. |
| 2026-11-27 | `deployment-topology` | Derive endpoint, mount and operation wiring from the descriptor. |
| 2026-11-27 | `effective-passports` | Compile six passports into one effective space policy and digest. |
| 2026-11-27 | `harness-boundary` | A supervised adapter owns every Hermes-specific format and inventory. |
| 2026-11-27 | `ingress-ownership` | A stateless ingress routes a signed request to the owner, which verifies pairing and scope. |
| 2026-11-27 | `memory-authority` | Memory-hub owns vault revisions and publication. |
| 2026-11-27 | `operation-replay` | A retryable effect carries a stable identity and rejects changed input for the same key. |
| 2026-11-27 | `orphan-janitor` | Reconcile only resources owned by the installation after a creation grace period. |
| 2026-11-27 | `owner-requests` | Tool-hub binds an inspectable action and human answer to its initiating job. |
| 2026-11-27 | `package-hosts` | Review package inputs and declared hosts before building and pinning a runnable image. |
| 2026-11-27 | `persona-authority` | Persona edits require their own authority if scheduled. The consumer is unscheduled. |
| 2026-11-27 | `principal-scope` | Resolve identities from verified links and token claims, with scoped audited delegation. |
| 2026-11-27 | `release-recovery` | Recover one coherent set of data and digest pins. |
| 2026-11-27 | `service-key-lifecycle` | Bootstrap scoped service identity with proof of key possession and freshness. |
| 2026-11-27 | `skill-cutover` | The verified skill transfer preserves revision references and pending effects. Its historical sequence lives in Git. |
| 2026-11-27 | `space-ownership` | Workspace data and runtime renders have different owners and storage. |
| 2026-11-27 | `terminal-execution` | Bind terminal admission, bounded output and replay to one operation identity. |
| 2026-11-27 | `terminal-hardening` | Real worker isolation uses Landlock, seccomp, network isolation and process supervision. |
| 2026-11-27 | `worker-lifecycle` | A worker generation fences leases, and freeze applies only to idle work. |
| 2026-11-27 | `workspace-scripts` | Keep program sources in workspace storage and compile inside the worker. |
| 2026-11-28 | `domain-ownership` | Give every state, rule and storage boundary one owner. |

Detailed retained records live in `adr/`. [Proof](proof.md) preserves
invariant IDs from retained and condensed decisions.
