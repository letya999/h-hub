# Record each decision in its topic ADR

## Context

Project rules and product scope belong in AGENTS.md, vision and ADRs. The
ownership and proof registers record the current owner and evidence.

## Decision

Maintain one ADR per topic. Add a dated owner decision to that ADR in a
separate commit with an Owner-Decision trailer. Create a new ADR for a new
topic. Use a transfer marker when moving an invariant to another ADR.

## Owner decisions

On 2026-12-07 the owner approved topic-level ADRs and dedicated policy commits.
The rules apply to the staged commit and the CI revision range. Protect main
with required checks and owner review according to the repository setup.

## Invariants

Each decision names its owner, date and scope. Each transferred invariant
keeps its ID and proof register entry.

## Rejected

A separate decision journal, multiple active ADRs for one topic, and
changing policy and product code in the same commit.
