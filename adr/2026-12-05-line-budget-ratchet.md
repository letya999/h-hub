# Keep repository budgets as ceilings

## Context

Package growth can evade function and file limits. Markdown line counts reward long paragraphs.

## Decision

Charge each Go file to one path budget and aggregate nested budgets by service.
Count methods and same-package functions that first take a pointer to the type.
Include fields reached through embedding. Consolidate behavior to meet ceilings.
Report fact and delta with just budget. The just budget-tighten command lowers ceilings to fact.
Measure documentation in words and cap ADR count and line width outside tables.

## Owner decisions

On 2026-12-05 the owner required approval and separate commits for budget increases.
On 2026-12-07 the owner approved temporary ceilings measured at 6e6d770 and a reduction
of 3,000 production lines by the end of stage 8. Lower ceilings after each stage.

On 2026-12-07 the owner approved 208 characters per documentation line outside tables.
Consolidate and reflow ADRs before enforcing the limit.

On 2026-12-07 the owner authorized necessary, justified increases. Enable strengthened
type checks with exact temporary ceilings for existing excesses after reducing coupling.
The global ceiling stays at 20. Reduce the exceptions as the affected types shrink.
Allow measured archtest growth for embedded types, operation counting and budget commands.

On 2026-12-07, centralize cleanup exceptions and typed errors. Freeze suppressions
per file and linter. Apply mnd to added lines while removing existing findings.

## Invariants

Every change fits the active ceilings. Each increase requires an owner-decision commit.

## Rejected

Lower bounds on size, Markdown counted only in lines, and growth by moving code between packages.
