# Give each retryable effect one stable operation identity

Contract standard for owner review. Terminal one-shot receipts implement the reference case.

## Context

The transport header, `CreateJob.Idem`, workspace `Key` and a natural provider update ID all exist. Their spelling cannot tell a caller whether retrying is safe.

## Decision

For each mutating operation name the owning service, authenticated scope, stable identity, payload binding, retention horizon and response after a lost reply. Use a natural key only where the same immutable event really is the same operation (for example a channel update). Otherwise generate a client key once and propagate it unchanged. If both the header and DTO carry it, require agreement or document a single authoritative field. Read-only queries need no effect receipt.

Atomically claim scope + key and bind normalized effect-bearing input. For a finished identical operation return the prior outcome. Same key with different effect-bearing input is a conflict. For an in-flight or ambiguous non-repeatable operation return its known status or `uncertain`. Do not execute a second time. Scope retention to the retry horizon; document behavior for requests older than it. An HTTP idempotency header by itself provides no replay store.

`terminal_calls` binds the run/key to an argument digest and result. The workspace endpoint currently only requires a nonempty key before calling the filesystem. A retried remove or edit can produce a different result after its first response is lost. Preserve replay semantics when moving file operations to tool-hub.

## Rejected

A universal middleware cache cannot atomically commit a filesystem write, provider action or service database receipt on behalf of their owners.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.operation-replay.workspace-replay` — A retried workspace mutation must return the first outcome for an identical key and refuse changed input under that key.

[Transport key](../shared/httpapi/client.go), [job contract](../contracts/task/v1/types.go), [terminal receipt](../services/tool-hub/internal/svc/terminal_receipt.go), [workspace path](../services/spawn-controller/internal/svc/workspace_access.go).
