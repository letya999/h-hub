# Keep repository budgets as ceilings

## Context

Function and file limits constrain individual declarations. Service totals
also need ceilings so code cannot grow by moving between files or packages.
A line limit on Markdown rewards putting long paragraphs on one line.

## Decision

Count production and test Go lines in the declared path budgets. Assign every
file to one budget and report the service total including nested budgets.
Count methods and same-package functions that first take the service type.
Count the fields reached through struct embedding. Bring services within
the ceiling by removing or consolidating behavior.

Keep one upper ceiling for each budget. Report fact and delta with
just budget. The just budget-tighten command lowers ceilings to observed
counts and refuses increases. Measure documentation in words and enforce
an ADR count and line length limit. Exclude Markdown table rows from the
line length limit.

## Owner decisions

On 2026-12-05 the owner required separate owner approval for raised budgets.
On 2026-12-07 the owner approved temporary ceilings measured at 6e6d770 and
a target of removing 3,000 production lines by the end of stage 8. Lower
ceilings after each stage.

On 2026-12-07 the owner replaced the 120-character ADR limit with 208
characters outside tables. Consolidate and reflow the ADRs before enabling
the check. Remove excess service coupling before enabling the strengthened
type limits.

## Invariants

Each change fits the active ceilings. Increases require a separate
owner-decision commit.

## Rejected

A lower-bound gate that penalizes recent deletions, counting documentation
only in lines, and gaining budget by moving code to a new package.
