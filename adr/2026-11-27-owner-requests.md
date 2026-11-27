# Bind a human answer to its initiating job and action

Records phase 10 and the terminal integration. Prompt integrity and cancellation pairing remain under review.

## Context

A yes/no reply can arrive in the wrong thread, twice, or after its original job has finished. The caller can also supply text that looks like an approval.

## Decision

Tool-hub owns the pending request and terminal answer state. Task-engine owns the waiting job. Channel-hub delivers the prompt and resolves the verified respondent. Bind the initiating owner, space, job, conversation and channel/thread. Only trusted tool implementations form executable approval requests. For a concrete action bind the normalized action fingerprint, and consume the human yes once in the resumed job. Refuse a changed action, another recipient and a stale or already-settled request.

`config.approvals.mode` is evaluated after tool admission. `ask` waits for the human. In the present implementation `auto` and `bypass` resolve ordinary approvals immediately and record the mode as actor. Free-text questions and choices still require a human. Operations requiring explicit human approval, including reviewed skill publication, use a separate call that enforces it. Expiry and cancellation must release both sides without authorizing execution. Request and waiting-job deadlines must agree on the effective cut-off, including after restart.

The terminal currently binds all normalized arguments but displays only `argv[0]` or an 80-byte shell preview and the directory. Distinct actions can render identically. Require an unambiguous, redacted, inspectable description including meaningful arguments, target and interactive scope. Treat an answer to opening a PTY as approval for the stated session scope.

## Rejected

Model-authored approval text or a reusable chat yes would separate the owner's understanding from the executable action.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.owner-requests.inspectable-action` — Two materially different approved actions must be distinguishable to the human before either is authorized.

[Trusted action consumption](../services/tool-hub/internal/ownerreq/action.go), [request pairing and deadline](../services/tool-hub/internal/ownerreq/ops.go), [terminal prompt](../services/tool-hub/internal/svc/terminal.go), [owner and expiry e2e](../test/e2e/channel/ownerreq_proof_test.go), [skill approval](../services/tool-hub/internal/svc/skills.go).
