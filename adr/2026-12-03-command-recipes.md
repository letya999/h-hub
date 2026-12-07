# CLI and SSH connectors

## Context

Some bounded external actions are expressed as commands. The owner reviews
the program, typed argument template and effect before enabling a connector.

## Decision

Tool-hub pins the CLI image or SSH peer, argv template, parameter schema,
time and output budgets, credential delivery and reviewed effect. Validate
every input against the same schema exposed to Hermes. Expand each
placeholder into one argument. CLI runs one command in an isolated worker
with the reviewed environment or files from broker's sealed envelope.

For SSH, egress verifies the approved host, port, user and host key before
applying the owner's SSH key in memory. Execute a single reviewed command
with escaped argument data and bounded output. Refuse a PTY, forwarding and
an executable chosen by the caller. A private address requires the
operator allowlist and the approved peer. Return the bounded exit status
and output as untrusted data.

The recipe declares the command effect. An unspecified effect is write
and needs one approval for the exact arguments. Recheck the approved
credential recipient and call binding before execution. Reuse the
[connector lifecycle](2026-11-30-connector-catalog.md) and
[network and delivery policy](2026-12-06-connector-plane.md).

## Owner decisions

On 2026-12-07 the owner retained reviewed CLI and SSH command recipes within
the same connector model. The SSH key belongs to the chosen owner account.

## Invariants

Owns invariant `adr.command-recipes.bounded-call`.
Owns transferred invariant `adr.ssh-connector-key.scoped-lease`.

## Rejected

Shell templates with executable user input, arbitrary SSH sessions and
provider-specific credential handling in the agent.
