# Bind terminal approval, output and replay to the operation

Records the phase 14 execution path. Approval presentation and durable sessions remain under 14c review.

## Context

An argument vector, a shell program and a write to an existing PTY have different effects. Losing an HTTP response is especially costly when a command changed files.

## Decision

`terminal_exec` accepts direct `argv` or one shell `command` executed by bash. Only the latter interprets pipelines and redirection. Both pass through tool-hub admission and the configured approval path before dispatch. Skill execution additionally binds the reviewed revision and script. Hash the normalized arguments for approval, bind the receipt key to run plus client key, return the finished receipt on identical replay, refuse changed content, and surface ambiguous dispatch as `uncertain` without an automatic rerun.

Cellinit preserves cwd, shell exports and foreground process state inside a PTY. `yield_ms` chooses an immediate result or a session handle. Read by cursor, write text or a control key (`ctrl-c` interrupts the foreground command), then explicitly close. Session operations reuse the opening approval. At revision `0ec74a8` they reacquire a worker without a durable session binding. The concurrent 14c change adds a tool-hub row for owner, space, worker generation, digest and cursor. Verify restart, stale generation, revocation and overlapping cursor updates before accepting this path. One-shot receipts do not establish exactly-once PTY writes.

The output contract needs a bounded tail, monotonic cursor, explicit gap on overwritten bytes and bounded spill reads. The intended ring size is 1 MiB and the spill holds up to 10 MiB in worker tmpfs. At `0ec74a8` the trim compares length with capacity after append and a short read can skip its prefix. The concurrent 14c change advances by bytes returned. Verify fixed memory under repeated small writes and when a *partly filled* ring first overflows. The valid retained length at that boundary is the previous length minus discarded bytes. Use a separate tail snapshot for the final result.

## Rejected

A command allowlist cannot describe a shell session. Resubmitting after an unknown result can apply a non-idempotent command twice.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.terminal-execution.bounded-continuation` — Chunked output beyond the ring capacity must stay within the byte budget and a resumed read must report every skipped range.

[Tool dispatch](../services/tool-hub/internal/svc/terminal.go), [receipt machine](../services/tool-hub/internal/svc/terminal_receipt.go), [session implementation](../cmd/cellinit/internal/cellinit/terminal_linux.go), [ring](../cmd/cellinit/internal/cellinit/ringbuf.go), [worker spill](../cmd/cellinit/internal/cellinit/spill_linux.go), [approval e2e](../test/e2e/channel/terminal_test.go#TestTerminalOwnerApprovalMatrix).
