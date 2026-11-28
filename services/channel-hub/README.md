# channel-hub

## Purpose

Owns Telegram and mock-channel intake, command routing and answer delivery.

## Zone and neighbors

Edge zone. The operator injects mock updates and reads its mock outbox.
Channel-hub calls identity-hub for links and task-engine for jobs through
declared service edges ([TestMockChannelThreeUsers](../../test/e2e/channel/channel_test.go)).

## Owns

Its database holds deduplicated inbound updates, delivery records,
conversation pointers and `mock_outbox`; it owns no principal or job state
([TestInjectDedupAndIsolation](internal/svc/intake_db_test.go)).

## Contracts

Implements `contracts/channel/v1` (`Inject`, `ReadOutbox`) and consumes
`contracts/identity/v1`, `contracts/task/v1`, `contracts/model/v1`
(`Usage`, `Routes` for `/usage` and `/model`) and `contracts/spawn/v1`
(`SetModel`)
([TestModelChannelCommands](../../test/e2e/channel/model_test.go)).

## Does not do

Task-engine owns job execution. Model execution, token issuance and tool
execution belong to their respective services. On a successful Telegram turn
the channel edits its progress message into the first answer part, or sends
the answer directly when it is ready first. Progress uses the intake state
and the stored Telegram message ID. Telegram receives plain text and ru/en
progress. [Telegram delivery and replay](internal/svc/telegram_reply_db_test.go#TestTelegramSuccessLeavesOnePlainAnswer).

## Machines

`intake`: queued → processing → waiting → completed or failed. `delivery`:
queued → sending → sent, failed, ambiguous or undeliverable. Both have
deadlines and are swept by channel-hub. A fresh Telegram post enters
`posting` before the Bot API call and expires as `ambiguous` if its
receipt is lost. [Lost post receipt](internal/svc/telegram_reply_db_test.go#TestTelegramLostPostReceiptDoesNotResend).
`mock_thread` is long-lived and
changes on `/new` ([TestInjectDedupAndIsolation](internal/svc/intake_db_test.go)).

## Config

`HHUB_SUB`, `HHUB_DSN`, `HHUB_KEYS` and `HHUB_ENDPOINTS`;
loaded once in `internal/config`.

## Runbook

Run `just stack` and use `hubctl chat <user>`. `/healthz` checks the database.
Inspect the service log, FSM outbox and `mock_outbox` when a delivery stalls.
Service alerts use the same delivery path and accept only declared service
edges ([TestOperatorAlert](../../test/e2e/lifecycle/operator_alert_test.go)).
The channel checks the spawn watchdog and sends a direct operator alert
for each stale tick ([TestStaleSpawnTickRefusesHealth](../../test/e2e/lifecycle/watchdog_stale_test.go)).
Long answers become five text parts plus a remainder file
([Warm Hermes delivery scenario](../../test/e2e/channel/warm_channel_test.go)).
An owner question includes the turn introduction in one message. When the
text exceeds Telegram's message limit, a single document carries the full
text, a caption and the choice buttons.
[Mock round trips](../../test/e2e/channel/ownerreq_test.go),
[Telegram document delivery](internal/svc/telegram_test.go#TestLongRequestIsOneDocumentWithChoices).
