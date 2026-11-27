# Keep channel delivery tied to the durable conversation and job

Records channel mapping and the phase 14c progress contract. Owner review pending.

## Context

A provider update, a job and a displayed message have different identifiers and can be observed in different orders.

## Decision

Channel-hub normalizes input, deduplicates provider updates, resolves the verified channel binding and maps to a stable conversation. Mock keys by external handle. Telegram keys by chat and topic. A new conversation rotates the handle for that key. Task-engine owns job state and execution order. Channel-hub owns the durable delivery records, provider message IDs and retries. Preserve topic and attachment association across jobs. Bound photos and resolve the effective route's vision capability before forwarding. Refuse unsupported attachments explicitly at the adapter boundary.

Render status from authoritative job state and a per-intake delivery record. Late working events cannot replace a final answer. Reuse the visible Telegram message for edits and tolerate already-applied edits. A fresh provider send followed by a failed local transaction is an ambiguous external effect. Local deduplication alone does not establish exactly-once delivery to Telegram. Establish the duplicate policy and test both delivery orders, restart and lost acknowledgement.

Keep ru/en text in the shared catalog and select the recipient's language. Current status and several photo/error paths pass `locale.EN` directly. Phase 14c should exercise two languages on the same state transitions. Use semantic state for ordering and terminality, independent of its translated rendering.

## Rejected

A timer or the translated status text is a poor source of truth about job completion. A synthetic mock delivery cannot establish Telegram acknowledgement semantics.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.channel-delivery.terminal-progress` — Restart and delayed status delivery must preserve the final answer in the correct topic and recipient language.

[Thread mapping](../services/channel-hub/internal/svc/thread.go), [job polling](../services/channel-hub/internal/svc/worker.go), [provider send and status](../services/channel-hub/internal/svc/tgsend.go), [delivery order checks](../services/channel-hub/internal/svc/telegram_reply_db_test.go), [photo checks](../services/channel-hub/internal/svc/photo_db_test.go).
