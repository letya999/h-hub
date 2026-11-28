# Keep channel delivery tied to the durable conversation and job

Records channel mapping and the phase 14c progress contract. Owner review pending.

## Context

A provider update, a job and a displayed message have different identifiers and can be observed in different orders.

## Decision

Channel-hub normalizes input, deduplicates provider updates, resolves the verified channel binding and maps to a stable conversation. Mock keys by external handle. Telegram keys by chat and topic. A new conversation rotates the handle for that key. Task-engine owns job state and execution order. Channel-hub owns the durable delivery records, provider message IDs and retries. Preserve topic and attachment association across jobs. Bound photos and resolve the effective route's vision capability before forwarding. Refuse unsupported attachments explicitly at the adapter boundary.

Render status from authoritative job and intake state and a per-intake delivery receipt. Late working events cannot replace a final answer. Reuse the visible Telegram message for edits and tolerate already-applied edits. Record fresh posts in the delivery machine before calling Telegram. When the receipt is lost, the delivery expires as ambiguous and the outbox cannot send it again.

Keep ru/en text in the shared catalog. Telegram progress renders in the language stored with the intake. Use semantic state for ordering and terminality, independent of its translated rendering.

## Rejected

A timer or the translated status text is a poor source of truth about job completion. A synthetic mock delivery cannot establish Telegram acknowledgement semantics.

## Invariants

See the [proof register](../docs/invariants.md).

- `adr.channel-delivery.terminal-progress` — Restart and delayed status delivery must preserve the final answer in the correct topic and recipient language.

[Thread mapping](../services/channel-hub/internal/svc/thread.go), [job polling](../services/channel-hub/internal/svc/worker.go), [provider send and status](../services/channel-hub/internal/svc/tgsend.go), [delivery order checks](../services/channel-hub/internal/svc/telegram_reply_db_test.go), [photo checks](../services/channel-hub/internal/svc/photo_db_test.go).
