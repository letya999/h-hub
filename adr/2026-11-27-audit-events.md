# Keep evidence of decisions at the service that made them

Records existing evidence stores and the retention design for owner review.

## Context

Operators need to distinguish who authorized a call, whether a command ran, and whether an answer was delivered. Those facts are committed at different boundaries.

## Decision

FSM history records transitions and actors. The transactional outbox carries pending effects. Tool-hub records an admission receipt with space, run, job, requested/current digests, toolset, tool, required capability, decision, reason and timestamp. A receipt proves a decision at a point in time. Completion requires executor evidence. Identity-hub records operator delegation. Credential-broker records secret operations as metadata in its protected database. Channel delivery records identify provider delivery. Log lines are diagnostic and can disappear independently.

Correlate by stable owner/space and job/run or operation ID where applicable. Keep linked IDs across services, with one writer for each fact. Exclude credential fields, token bytes, prompt bodies and arbitrary command output from audit. Add a durable audit row in the same transaction as the state change, or document the distinct boundary where an external effect is uncertain.

The blueprint sets different retention horizons: 180 days for audit, 30 for run events and receipts, 90 for jobs. These are design targets. The receipt insert and broker audit paths do not themselves implement that schedule. Before claiming retention, prove pruning and archive recovery under an injected clock while preserving replay and open cases.

## Rejected

Consolidating service databases into a global writable audit ledger would add another owner. Counting an allow receipt as proof of command completion would misreport a failed or refused execution.

## Invariants

Acceptance is deferred to phase 21. See the [proof register](../docs/invariants.md).

- `adr.audit-events.retention-boundary` — Retention must remove eligible expired records without erasing evidence needed for an active operation or its promised replay window.

[Admission receipts](../services/tool-hub/internal/svc/store.go), [FSM history](../shared/fsm/transition.go), [broker audit](../services/credential-broker/internal/svc/ops.go), [operator audit](../services/identity-hub/internal/svc/svc.go).
