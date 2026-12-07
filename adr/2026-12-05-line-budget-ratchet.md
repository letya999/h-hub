# Keep repository budgets as ceilings

## Context

Growth evades budgets.

## Decision

Budget Go by path and service.
Count methods, embedded fields and receiver-first functions.
Meet ceilings by consolidation.
Report deltas with just budget; just budget-tighten lowers ceilings.
Cap documentation words, ADR count and non-table line width.

## Owner decisions

On 2026-12-05 the owner required approval and separate commits for budget increases.
On 2026-12-07 the owner approved temporary ceilings measured at 6e6d770 and a reduction
of 3,000 production lines by the end of stage 8. Lower ceilings after each stage.

On 2026-12-07 the owner approved 208 characters per non-table documentation line.

On 2026-12-07 the owner authorized necessary, justified increases. Enable strengthened
type checks with exact temporary ceilings for existing excesses after reducing coupling.
The global ceiling stays at 20. Reduce the exceptions as the affected types shrink.
Allow measured archtest growth for embedded types, operation counting and budget commands.

On 2026-12-07, centralize cleanup exceptions and typed errors. Freeze suppressions
per file and linter. Apply mnd to added lines while removing existing findings.

On 2026-12-07 the owner approved four e2e test lines for CI Hermes timing.

On 2026-12-07 the owner approved eight tool-hub production lines to preserve
terminal approval provenance and 25 e2e test lines for explicit connector
approvals and CI regressions. Tighten both ceilings after stage 1.

## Invariants

Every change fits the active ceilings. Each increase requires an owner-decision commit.

## Rejected

Lower bounds on size, Markdown counted only in lines, and growth by moving code between packages.
