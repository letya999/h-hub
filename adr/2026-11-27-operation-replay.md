# Bind retries to one operation identity

A retryable effect carries a stable identity. A repeated call with identical input returns the original outcome, and changed input under the same key is refused.

Invariant `adr.operation-replay.workspace-replay`.
