# Phase <ID> · <title>

Scope comes from [the phase plan](plan.md) and [vision](../vision.md).
Keep the brief to one page.

## Scope

State the result, what the phase includes and what it defers.

## Owners

Use names from [ownership](../ownership.md). List every added table,
volume, operation and concept. An unassigned concept needs an
owner decision before implementation.

Ownership base: <full Git SHA at phase start>

| Kind | Item | Owner |
|---|---|---|
| concept | `example` | service-name |

## Readiness

| Criterion | Named test | CI group |
|---|---|---|
| Observable behavior and refusal | TestName | group-name |

List external dependencies by pinned image digest or real server. Record
the paths retired by the change. The PR report links each criterion to
its passing job and records the fresh review verdict and owner-approved
deferrals.
