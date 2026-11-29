# Phase 15 report

The mock channel and scripted model invoked two MCP servers and the GitLab CLI through tool-hub. Each call ran in an isolated local worker. The operator installed all three public images by digest. [Approved profiles](../../test/fixtures/worker-recipes.yaml)

| Acceptance criterion | Observed result |
| --- | --- |
| MCP probe and call | The official Go SDK initialized both servers and verified their inventories. The time server returned UTC. The filesystem server listed a freshly written, unpredictable marker from the mounted workspace. [Mock-channel scenario](../../test/e2e/channel/oci_test.go) |
| Changed inventory | A changed inventory digest hid the time tool and denied a direct call. After fresh approval, the tool appeared in the projection and returned UTC again. [Admission scenario](../../test/e2e/channel/oci_test.go) |
| CLI admission | The GitLab CLI read its configuration on the local worker. Tool-hub returned the exit status. The worker refused caller-supplied argv and a second call identity. Revoking the grant removed the tool and denied invocation. [CLI scenario](../../test/e2e/channel/oci_test.go) |
| Credential scope | The sampled broker value reached the worker for the exact call, and a different call could not consume it. The child received credentials through its configuration. Its argv and environment, Docker Inspect and the channel transcript contained no secret value. [Child process test](../../cmd/cellinit/internal/cellinit/cli_linux_test.go) · [Worker inspection](../../test/e2e/channel/oci_test.go) |
| Immutable image | Activation fetched a missing approved digest and resolved its content ID. A later claim used that ID without a registry fetch. Tests also exercised a cached mutable tag, an unknown profile and an unselected profile. [Docker API boundary](../../services/spawn-controller/internal/backend/oci_test.go) · [Worker claims](../../test/e2e/channel/oci_test.go) |

## Release checks

The protected [implementation check](https://github.com/letya999/h-hub/actions/runs/46252230990) tested `542a980844e22c89b1a1cb1aed69f2aa484e9247` in [PR #32](https://github.com/letya999/h-hub/pull/32). The full local gate passed on the pinned Linux stack. Its mandatory end-to-end suite took 523 seconds under the 600-second limit. A separate worker dispatcher allowed MCP projection to acquire its worker while Hermes was starting. If a claim response is lost before dispatch, tool-hub can repeat the claim with the same lease key within the projection deadline. [Claim regression](../../services/tool-hub/internal/svc/oci_claim_test.go)

The separate recovery rehearsal at `c278e6a` restored nine databases, opened the sealed broker snapshot with 35 connections, resumed the saved conversation, read the workspace file and selected the saved skill revision on its read-only mount. On a separate Postgres installation initialized with the published `v0.0.14` migrations, the operator cutover moved a passport-only skill into tool-hub and preserved its exact text. Phase 15 retains the six source tables for the following release. [Cutover and recovery](../validation.md)

The offline transfer also checks for connected writers when the service role cannot see their session details. PostgreSQL masks other users’ activity. The regression first reproduced the missed administrator session, then verified refusal while connected and success after disconnect. [Database regression](../../tools/skill-transfer/transfer_db_test.go)
