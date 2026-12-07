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

2026-12-05: Approve each increase in a separate owner decision commit.

2026-12-07:

- Match 6e6d770 temporarily, cut 3,000 production lines by stage 8 and tighten after each stage.
- Limit documentation to 208 characters per non-table line.
- Allow justified increases and exact type exceptions after reducing coupling. Keep the default
  at 20 and tighten each exception as the type shrinks. Budget archtest for expanded types,
  operation counts and budget commands.
- Centralize cleanup exceptions and typed errors. Freeze suppressions by file and linter.
  Check added lines with mnd.
- Allow four e2e lines for Hermes timing, eight tool-hub lines for terminal approval provenance
  and 25 e2e lines for connector approval regressions. Tighten after stage 1.
- Allow 22 meta-test lines for OAuth import denials and exact exceptions until stage 7.
- For H8, allow up to 120 production and 20 test lines for cleanup, error context and limits.
- For H10, allow nine production and nine test lines for checked subtests and refusal evidence.

## Invariants

Every change fits the active ceilings. Each increase requires an owner-decision commit.

## Rejected

Lower bounds on size, Markdown counted only in lines, and growth by moving code between packages.
