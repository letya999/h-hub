# Phase S2 · Ownership and proof

## Scope

Publish one ownership map, relocate owner decisions and proof, and enforce
the phase document inventory and ownership boundaries. Connect the existing
operator model read operations to hubctl so the descriptor edge also has
a product caller. S3 owns the CI
redesign. S4 owns the implementation changes marked target. S5 owns new
runtime evidence and reviews overdue proof assignments.

## Owners

Ownership base: initial inventory

| Kind | Item | Owner |
|---|---|---|
| concept | `ownership map` | repository |
| concept | `proof register` | repository |
| concept | `phase brief` | repository |

## Readiness

| Criterion | Named test | CI group |
|---|---|---|
| Every migration table, descriptor volume, contract operation and command has one owner | TestRepo | check |
| Each declared edge has a production caller, and existing decision boundaries reject foreign callers | TestRepo | check |
| A brief names registered owners, the documentation inventory stays within budget, and violations fail | TestBroken | check |
| Stable IDs retain their assigned evidence and deferred assignments resolve to the plan | TestTraceRejectsUnknownReferenceAndMissingID | check |

External runtime checks use the unchanged workflow and digest in
`deploy/hermes-image.ref`. Remove superseded guides and historical phase
documents after moving their current rules. Record document sizes and CI
evidence in the phase report.
