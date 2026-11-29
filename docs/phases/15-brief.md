# Phase 15 · MCP and CLI in local workers

## Scope

Tool-hub admits each call through the effective grants. For MCP it uses
one reviewed inventory and the official Go MCP SDK. Cellinit bridges the
worker connection to the reviewed server command on stdio. CLI calls use
an explicit argument contract. Spawn-controller owns image activation,
worker claims and credential delivery. Credential-broker owns secret values.
Both executors reuse the existing Worker lifecycle and local transport.

The operator approves a public OCI image by digest. Image acquisition
happens at approval. A worker claim uses the installed image. Local
execution is offline. Registry search and connector onboarding follow in
phase 16, remote targets in phase 18 and user secrets in phase 19.

## Readiness

- Use the mock channel, scripted model and real offline workers. Probe
  the reference OCI servers with MCP initialize and tools/list, then call
  a named tool. The local reference cases are time in UTC and listing an
  explicitly mounted workspace directory. Pin the exact image digests
  in the reproducible fixtures. The local GitLab CLI case reads the
  configured credential through its normal configuration command.
- Change a reviewed tool definition. Its projection disappears and its
  call is denied until the changed inventory receives fresh approval.
  Direct calls undergo the same authorization as projected calls.
- Exercise an approved GitLab CLI operation against a local target with
  a per-call broker credential. Reject arguments outside the declared
  operation. Check argv, child environment and Docker Inspect for the
  test credential. A different call cannot reuse it.
- Demonstrate that activation pulls a missing approved digest and that
  a subsequent claim runs without a registry fetch. A mutable reference
  or an unapproved image cannot be invoked.
- Pass the full local `just check` and protected PR check. Record the
  checked SHA, CI run and result for each criterion before tagging
  the accepted main revision `v0.0.15`.
