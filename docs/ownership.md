# Ownership

The service headings name the owner. Built entries describe current code and target entries describe approved placement. Retired entries name historical migrations in their original database. Built rows name the owners of writable replacements.

## Service edges

[The deployment descriptor](../deploy/descriptor.yaml) owns the exact
operation edges. Each edge names the caller, callee and approved operations.
Channel-hub calls identity, task, tool, model, spawn and broker. Task calls
identity, spawn, channel, harness and tool. Spawn calls broker, tool and
harness. Harness calls task, model and tool. Tool calls spawn, identity,
channel and task. Model calls spawn and broker. Hubctl is the operator client.

The path starts at channel intake, queues a job in task-engine, and enters
Hermes through the pinned adapter. Model and tool calls take their separate
paths. Run receipts return to task-engine for channel delivery.
See `TestServiceEdgeMatrix`, `TestSpaceTCPMatchesDescriptorMatrix`
and `TestProductDockerSocketOnlySpawnController`.

## identity-hub

Control plane · Postgres. Resolve people and issue scoped identity.

- Principal and link-code machines, confirmed channel links, nonces, signing keys and operator audit.
- Token kinds are run, service, operator, owner, bot, proof and act-as. Identity issues and scopes service, run, link and act-as credentials. Operator, bot and proof material originate in their declared installation paths.
- Boundary. Tenant jobs live in task-engine. Credential values live in credential-broker.
- Target. Use the shared CanAct predicate over verified claims. Keep issuance within identity-hub.

| Status | Kind | Items |
|---|---|---|
| built | table | `channel_links`, `link_codes`, `nonces`, `operator_audit`, `principals`, `signing_keys` |
| built | volume | `keys-identity-hub` |
| built | contract | `identity` |
| built | operation | `identity.ActAs`, `identity.CreatePrincipal`, `identity.DeactivateHuman`, `identity.IssueServiceToken`, `identity.LinkBegin`, `identity.LinkConfirm` |
| built | operation | `identity.MintLinkToken`, `identity.MintRunToken`, `identity.Resolve` |

## task-engine

Control plane · Postgres. Orchestrate durable jobs, run admission and receipts.

- Job and run machines, per-conversation queue, holds, reports and operator alerts.
- Dispatch loop and effects cancel-run, release-runtime and operator-alert.
- Boundary. Spawn-controller launches runtime containers. Channel-hub formats and delivers messages. Tool-hub owns approvals.
- Resolve and rotate channel-address bindings. Keep the assigned conversation ID during transfer.

| Status | Kind | Items |
|---|---|---|
| built | table | `conversations`, `holds`, `jobs`, `operator_alerts`, `run_events`, `runs` |
| built | table | `channel_conversations` |
| built | volume | `keys-task-engine` |
| built | contract | `task` |
| built | operation | `task.CancelJob`, `task.CreateJob`, `task.GetJob`, `task.GetRequestTurn`, `task.GetRun`, `task.ListJobs` |
| built | operation | `task.ReportRun`, `task.RetryJob`, `task.SetHold`, `task.UnquarantineJob` |
| built | operation | `task.ChannelConversation` |

## spawn-controller

Control plane · Postgres. Own the Docker lifecycle of spaces and workers.

- Passport compilation, effective digest, layers, activation, registry.yaml, capabilities.yaml and platform templates.
- Runtime, worker and worker-scope machines cover intent-first launch, worker generation and lease, socket slots, restart and reconciliation.
- Effects docker-create, docker-rm, worker create/stop, notify-restart, restart-idle, render-reset and remove-sessions.
- Owns the lifecycle of each Docker-managed Hermes session volume. Its contents are interpreted by harness-runtime.
- Tool-hub supplies signed worker admission. Spawn-controller checks the owner, digest and signature and records the installed image ID.
- Boundary. Tool-hub owns content and admission. Harness-runtime owns Hermes paths, masks and formats. Identity-hub owns tokens.
- Target. Record image pins when an operator approves a recipe. Render neutral inputs and mount the adapter manifest. Keep only owner, generation and digest checks at the compute boundary.

| Status | Kind | Items |
|---|---|---|
| built | table | `activations`, `effective_specs`, `image_pins`, `intents`, `layer_revisions`, `runtimes`, `spaces` |
| retired | table | `skill_change_receipts`, `skill_choices`, `skill_imports`, `skill_revisions`, `skill_selections`, `skill_sources` |
| built | volume | `keys-spawn-controller`, `hhub-render`, `hhub-space-worker-sockets` |
| built | contract | `spawn` |
| built | operation | `spawn.Activate`, `spawn.ClaimWorker`, `spawn.CreateSpace`, `spawn.DestroySpace`, `spawn.DrainRuntime`, `spawn.EditConfig` |
| built | operation | `spawn.CheckGrant`, `spawn.EnsureRuntime`, `spawn.Explain`, `spawn.GetSpace`, `spawn.Preview`, `spawn.ReleaseRuntime`, `spawn.ResolveSpec` |
| built | operation | `spawn.RestartRequest`, `spawn.Rollback`, `spawn.SetModel`, `spawn.SubmitLayers`, `spawn.VerifyWorker`, `spawn.PinWorkerImage` |
| built | operation | `spawn.WatchdogStatus`, `spawn.WorkerLease` |
| built | operation | `spawn.BuildPackage` |

## channel-hub

Edge zone · Postgres. Receive, render and deliver channel-specific messages.

- Intake and delivery machines. Effects include send, tg-delete, tg-photo and poll-job.
- Telegram offsets, status and channel delivery receipts. The installer reads the former binding tables when upgrading.
- Deliver form requests to verified Telegram recipients and bound mock addresses. Ingress renders the page and credential-broker verifies submissions.
- Boundary. Identity-hub owns verified links. Task-engine owns jobs and conversations. Tool-hub owns human approvals.

| Status | Kind | Items |
|---|---|---|
| built | table | `credential_principals`, `deliveries`, `inbound_updates`, `mock_outbox`, `mock_threads`, `request_links`, `tg_offsets` |
| built | table | `status_cards`, `tg_status`, `tg_threads` |
| built | volume | `keys-channel-hub` |
| built | contract | `channel` |
| built | operation | `channel.Alert`, `channel.DeliverRequest`, `channel.Inject`, `channel.PublishStatus`, `channel.ReadOutbox`, `channel.RetractRequest` |

## tool-hub

Agent zone · Postgres. Admit calls and own their durable tool state.

- Single intended admission owner, invoked toolsets and receipts. Embeds the toolsets and platform skills.
- Owns durable workspace paths, immutable revision files, selections and the runtime skill view. The database retains a predecessor content column today.
- The connector catalog feeds each harness turn's admitted tool list. Harness-runtime owns live Hermes registration and spawn-controller renders the effective tools passport.
- Owns owner_request, terminal-call, terminal-session, connector-attempt and connector-recipe machines, plus terminal output, approval and replay receipts.
- Owns connector slots, resource verification journal and catalog import. Effects include execute-terminal-once, connector-finalize, connector-refresh-catalog and owner-request delivery and retraction.
- Boundary. Spawn-controller mounts content and manages worker lifecycle. Credential-broker holds secret values. Memory-hub is the vault owner.
- Owns normalized recipe facts, immutable recipes and their review. Per-tool capabilities and removal of transfer state and duplicate rights checks remain S4 targets.

| Status | Kind | Items |
|---|---|---|
| built | table | `connector_attempts`, `connector_journal`, `connector_resources`, `connector_slots`, `connector_zero_receipts`, `connectors`, `owner_requests` |
| built | table | `projection_cache`, `receipts`, `skill_change_receipts`, `skill_choices`, `skill_imports`, `memory_run_taint` |
| built | table | `recipe_catalog` |
| built | table | `skill_registry_cutover`, `skill_revisions`, `skill_selections`, `skill_session_catalogs`, `skill_sources`, `terminal_calls` |
| built | table | `terminal_sessions` |
| built | volume | `keys-tool-hub`, `hhub-workspace`, `hhub-skill-projections` |
| built | contract | `toolhub`, `ownerreq` |
| built | operation | `toolhub.AdmitCall`, `toolhub.DeleteConnector`, `toolhub.Invoke`, `toolhub.ListConnectors`, `toolhub.NotifyProjection`, `toolhub.PrepareSkillWorker`, `toolhub.ConnectorFormProgress` |
| built | operation | `toolhub.PrepareWorkspace`, `toolhub.Projection`, `toolhub.PurgeWorkspace`, `toolhub.RecipeExport`, `toolhub.RecipeImport`, `toolhub.SkillPrompt`, `toolhub.SkillSource` |
| built | operation | `ownerreq.AnswerRequest`, `ownerreq.BindRequest`, `ownerreq.CreateRequest`, `ownerreq.GetRequest` |
| built | operation | `toolhub.MemoryContext` |

## model-gateway

Egress zone · Postgres. Route model requests and enforce spend ceilings.

- Daily and per-run accounting, reservations, provider routing and spend events. Acquire provider credentials through the broker.
- Boundary. Harness-runtime owns turn behavior. Credential-broker holds secrets. Egress-gateway owns tool network mediation.

| Status | Kind | Items |
|---|---|---|
| built | table | `spend_events`, `usage_daily`, `usage_runs` |
| built | volume | `keys-model-gateway` |
| built | contract | `model` |
| built | operation | `model.Complete`, `model.Routes`, `model.Usage` |

## credential-broker

Secret zone · SQLCipher. Hold secrets and issue short-lived leases.

- Credential versions, audit events, boot metadata and skill credential bindings. Resolves and revokes scoped leases.
- Boundary. Tool-hub admits tools and spawn-controller supervises work. Neither owns raw credential storage.
- Owns paired intake and the paste, Authorization Code and Device Flow attempts, plus scoped leases, accounts, bindings and versions. The broker configures source resolution and owns the optional Secret Service data and socket volumes.

| Status | Kind | Items |
|---|---|---|
| built | table | `audit_events`, `connector_accounts`, `connector_bindings`, `connector_code_attempts`, `connector_device_attempts`, `connector_forms`, `connector_intake`, `connector_paste_attempts`, `connector_versions`, `credentials`, `fsm_history`, `fsm_machines`, `fsm_outbox`, `issue_decisions`, `meta`, `outcomes`, `skill_bindings`, `versions` |
| retired | table | `connector_forms_next`, `outcomes_next` |
| built | volume | `broker-data`, `keys-credential-broker` |
| built | contract | `cred` |
| built | operation | `cred.Acquire`, `cred.AcquireSkill`, `cred.BindSkill`, `cred.ListConnections`, `cred.Revoke`, `cred.SetSecret` |
| built | operation | `cred.SetSkillCredential`, `cred.Snapshot` |
| built | operation | `cred.OpenConnectorForm`, `cred.ConnectorFormView`, `cred.ConnectorFormAccounts`, `cred.DecideConnectorBrowser`, `cred.RejectConnectorAccount`, `cred.SubmitConnectorForm`, `cred.ConnectorFormState`, `cred.SettleConnectorForm`, `cred.AcquireConnector`, `cred.ObserveConnectorUse`, `cred.ForgetConnectorCredential`, `cred.RetireConnectorForm` |
| built | operation | `cred.StartConnectorOAuth`, `cred.CompleteConnectorOAuth` |

## harness-runtime

Space zone · no database. Supervise the pinned Hermes process.

- Hermes config translation, native inventory and masks, plugin, /opt/hermes paths, admission bridge and session format.
- Publishes the mount manifest in the adapter image and the pinned skill archives as build artifacts.
- Send run receipts to task-engine, model requests to model-gateway and tool requests to tool-hub.
- Boundary. Spawn-controller launches and mounts. Tool-hub decides admission. Model-gateway owns model routing.
- Target. Publish the adapter mount manifest and keep rendered Hermes config read-only to the upstream process.

| Status | Kind | Items |
|---|---|---|
| built | contract | `harness` |
| built | operation | `harness.CancelRun`, `harness.PrepareRestart`, `harness.SubmitRun` |

## cellinit

Worker PID 1. Execute the approved terminal, MCP or CLI request inside its generation.

- Worker socket HTTP protocol, process supervision, per-session buffers, Landlock and seccomp enforcement.
- Boundary. Spawn-controller owns containers and leases. Tool-hub owns terminal sessions and tool rights.

| Status | Kind | Items |
|---|---|---|
| built | binary | `cellinit` |
| built | contract | `worker` |
| built | operation | `worker./close`, `worker./exec`, `worker./healthz`, `worker./list`, `worker./mcp`, `worker./read` |
| built | operation | `worker./write` |

## hubctl

Operator contract client, including the descriptor principal operator.

- Install and doctor provision and verify service databases, roles and key material. Only cmd/hubctl/install opens Postgres.
- Installation owns backup, restore, postgres-data and KEK lifecycle. Services interpret their own exported data.
- `hubctl model usage|routes <owner> <space>` reads the existing model-gateway operations through an audited owner delegation.
- Boundary. Service APIs own domain operations and validation.
- Target. Each service provides its own offline export and verify mode.

| Status | Kind | Items |
|---|---|---|
| built | volume | `postgres-data` |
| built | binary | `hubctl` |

## keydist

Installation binary. Distribute per-service keys and descriptor-derived endpoint/config bundles.

- Runs once against the installation configuration. Owns distribution, while each service owns the use of its scoped keys.
- Worker recipe distribution through this binary exists today and retires in S4.
- Boundary. Tool-hub owns recipe catalog semantics and each service owns its data.

| Status | Kind | Items |
|---|---|---|
| built | binary | `keydist` |

## cliproxy

Opt-in provider infrastructure. Runs the pinned CLIProxyAPI integration.

- Provider-side authentication state. Model-gateway owns the product's routing and spend decisions.

| Status | Kind | Items |
|---|---|---|
| built | volume | `cliproxy-auth` |

## memory-hub

Agent zone · Postgres service.

- Boundary. Tool-hub owns tool calls. Credential-broker owns secrets.
- Owns Git vaults per owner and space, their volume, approved revisions, ingest, retrieval, governed publication and restore-time erasure replay.
- Target. Owns operation and line provenance records and the erased-source registry. Task-engine owns the completed-run trigger.

| Status | Kind | Items |
|---|---|---|
| built | table | `memory_scopes`, `memory_intents`, `memory_facts`, `memory_erasures`, `memory_extractions`, `memory_candidates`, `memory_run_recall`, `memory_path_use` |
| retired | table | `vault_heads`, `memory_proposals`, `memory_revisions`, `memory_terms` |
| built | volume | `memory-vault`, `keys-memory-hub` |
| built | contract | `memory` |
| built | operation | `memory.Stage`, `memory.Publish`, `memory.Recall`, `memory.Remember`, `memory.Extract`, `memory.Tidy` |

## egress-gateway

Egress zone · stateless service.

- Boundary. Model-gateway owns model traffic. Tool-hub owns tool admission.
- Enforce tool network boundaries. Read installation-reviewed MCP sockets and resolve each catalog request against the approved recipe, which carries the launch and access facts an operator declaration used to supply. For `sys.recipe-hosts`, tool-hub declares the peers and signs connector dispatches. Egress verifies the signature and checks the actual peer.

| Status | Kind | Items |
|---|---|---|
| built | contract | `egress` |
| built | volume | `keys-egress-gateway`, `local-mcp-sockets` |
| built | operation | `egress.ReadCatalog`, `egress.ResolveImage`, `egress.RemoteMCP`, `egress.FetchPackage`, `egress.FileExec` |
| built | operation | `egress.SSHExec`, `egress.ConnectorRead` |
| built | operation | `egress.OAuthProvider`, `egress.WebSearch` |

## ingress-gateway

Edge zone · stateless form transport.

- Boundary. Credential-broker verifies form pairing. Proactive-engine owns assignment triggers.
- Serve paired forms and forward submissions and OAuth callbacks to credential-broker. The first-party intake target relays ciphertext.
- Target. Dispatch signed webhooks to their domain owner.

| Status | Kind | Items |
|---|---|---|
| built | volume | `keys-ingress-gateway` |

## proactive-engine

Control plane · target Postgres service.

- Boundary. Task-engine owns job admission and dispatch. Spawn-controller owns worker lifecycles.
- Target. Own assignments, triggers, cursor state and attention budget.

## shared

Infrastructure used by services, contracts and tools.

- Store, migrations, FSM/CAS/deadlines, outbox storage, HTTP, errors, auth, log, locale, clock, proctree, lifecycle, seal and testkit.
- Shared FSM tables are per service database. The service owns the machine specs and events. Watchdog has SELECT-only access on the documented FSM schema.
- Boundary. Each service owns domain state and decisions.
- Target. One outbox dispatcher and CanAct over verified claims. Domain parsers and token issuance leave contracts for their respective owners.

## repository

Repository governance and proof.

- Descriptor declares networks, endpoints, mounts and token edges. Compose is generated from it.
- Spawn-controller owns the `<project>-connectors` plane: the network exists for leased connector workers only, egress-gateway is the single service attached, and the generator attaches no other service to it.
- Every service-to-service call needs a declared operation, a scoped token, a timeout and an idempotency key.
- Space containers have no database access. Worker control uses the socket volume as a narrow exception to the no-shared-volume rule.
- Zones are control, agent, edge, secret, egress and space. A transport route grants no service rights.
- The terminal e2e runner owns its per-run fixture and removes its containers and anonymous volumes on exit.

## Concepts

| Concept | Owner |
|---|---|
| ownership map, proof register, trace ID, gate, ADR | repository |
| actor, CAS, deadline, effect, history, outbox, sweeper | shared |
| principal, channel link, verified delegation | identity-hub |
| conversation, job, run, hold, operator alert | task-engine |
| channel update, Telegram offset, mock delivery | channel-hub |
| space, taxonomy, layer, grant catalog, effective digest, runtime drain | spawn-controller |
| worker generation, lease, socket slot, scope seal | spawn-controller |
| agent loop, Hermes inventory and session format | harness-runtime |
| capability admission, workspace, skill, terminal session, connector, recipe catalog | tool-hub |
| secret, credential lease, skill binding, verified pairing | credential-broker |
| model route, quota, spend | model-gateway |
| install ID, KEK, backup and restore | hubctl |
| vault, memory proposal | memory-hub |
| assignment, trigger, attention budget | proactive-engine |
