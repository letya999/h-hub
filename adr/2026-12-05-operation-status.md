# Project long-running operations as status cards in the channel

Status: accepted (owner decision B9). Invariant `adr.operation-status.projection` in the [proof register](../docs/proof.md).

A long operation — connector install, retry, rotation, restart, deletion, package build — is already a
durable FSM machine owned by its service. The user currently sees nothing between the answer receipt and
the final outcome, and the model promises delivery it does not own. Progress becomes a projection of
that machine: the owner publishes a full `OperationStatus` snapshot on every `fsm.Transition` in the
same transaction as the transition's other effects. The snapshot carries a monotonically increasing
`Revision`; a repeated, reordered or skipped delivery never corrupts the card because the highest
revision wins. Channel-hub renders the latest snapshot and never derives operation state of its own.

The core does not branch on a channel name. Each channel adapter declares `Capabilities{CanEdit,
MinEditInterval, Buttons, TextLimit}` once, and rendering follows from them: an adapter that can edit
keeps one card per operation and edits it in place within its interval budget, coalescing intermediate
revisions; an adapter that cannot edit posts only on step boundaries and at the outcome. Snapshots with
`Notify` set — the outcome and the states waiting for the user — must produce a user-visible
notification; how is the adapter's own choice. Telegram's delivery edit arrives silently, so its adapter
pairs the final edit with a short fresh message; that rule lives in the adapter, not the core. The
Telegram-specific `tg_status` table and turn-status path are replaced by the neutral
`status_cards(channel, operation, message_ref, revision)` projection, where `message_ref` is opaque
adapter data.

Time is reported honestly. Elapsed time is always shown. The hard limit is the deadline of the current
FSM state, which the machine already carries. A typical duration (p50–p90) is shown only when at least
five comparable finished steps have been measured. A percentage is shown only when the step itself knows
its work volume, such as layer bytes of an image pull. A step waiting for the user shows what the user
must do and the remaining form lifetime instead of an estimate.

The owner-request message itself becomes the card: when the user answers, the request delivery is not
followed by a separate receipt message. Each attempt owns its own card, so a failure of a previous
attempt stays inside that attempt's card instead of appearing as an orphan message before the next
request. The outcome carries the typed refusal reason and the actions that the machine actually permits
at that point. The model reads the same snapshot through a read-only operation instead of promising
delivery, and the final outcome is injected into the conversation as an event so the agent can continue
with the result.

Secrets never appear in a snapshot: details carry counts, bytes and typed reasons, never credential material or placeholders.
