# Connector v1 lifecycle

## Context

A connector lets an owner install a reviewed MCP or CLI from an external
source and use it through Hermes. Tool-hub owns the recipe, inventory and
lifecycle. External declarations, tool descriptions and results are untrusted
data. Hermes registration follows the [turn projection](2026-12-02-live-connector-catalog.md).

## Decision

A recipe digest binds source and pin, launch, account variants, network and
inventory. Launch selects stdio, remote MCP or CLI. Each account variant
declares the intake method, inputs, delivery and verification. Source intake
follows the [source decision](2026-12-01-connector-recipe-source.md).

Tool-hub uses one connector machine. `pending{gate: approval | form | probe}`
leads to `live` or `failed`. A live connector can enter `review-stale`, return
to `live` after review, or move through `deleting` to `gone`. Approval
deadlines belong to owner requests, form expiry to credential-broker and probe
deadlines to tool-hub. Operation status presents progress. Activation records
and enqueues its effects in the same durable transition.

`connectors.manage` covers install and removal. `connectors.review` covers
approval of the pinned launch and reviewed inventory. Invocation requires
`connectors.use` and an explicit connector selection in the effective passport.
`tools.use` covers platform tools. The restricted template grants platform tools
only. Recheck the effective passport, approval, inventory and binding at the
operation boundary.

Write is the default effect. An MCP tool can be recorded as read when it
declares `readOnlyHint` and lacks a true destructive hint, and the owner
approves that classification in the reviewed inventory. CLI supports an
explicit reviewed effect. Each write consumes one approval for the exact
tool name and arguments. Escape control, formatting and bidi characters in
approval text. A durable receipt prevents dispatch of the same approved
effect twice. An unobservable result requires an owner decision.

A changed inventory withdraws the affected connector from projection and
admission until reviewed. Delete revokes use, retires intake and credentials,
removes execution resources and settles outstanding effects before `gone`.
Provider output receives no tool, instruction or grant authority.

## Owner decisions

On 2026-12-07 the owner approved link-first installation, grants scoped to
connectors, and one approval for each write. Progressive inventory discovery
returns after the reviewed-inventory boundary has release evidence. Track it
in [issue 47](https://github.com/letya999/h-hub/issues/47).

## Invariants

Owns invariant `adr.connector-catalog.review-required`.
Owns transferred invariant `adr.recipe-is-the-declaration.single-approval`.
Owns transferred invariant `adr.connector-recipe-contract.evidenced-recipe`.
Owns transferred invariant `adr.connector-attempt.resumable`.
Owns transferred invariant `adr.mcp-inventory-admission.review-boundary`.
Owns transferred invariant `adr.connector-output-trust.explicit-approval`.

## Rejected

Operator recipe registration as the default, compatibility with old
passport selection rules, a separate connector-attempt machine, read access
from an unapproved hint, and batch approval for writes.
