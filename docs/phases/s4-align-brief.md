# Phase S4 · Service ownership

## Scope

Move admission, Hermes-specific behaviour, recipe and conversation state,
outbox dispatch and credential scope checks to the owners in the map.
Delete replaced paths. Preserve application data on existing installations.
S5 owns external evidence and the 14b acceptance run.

## Owners

Ownership base: 0bbba5113e39d24c0ce4e214172798acaebe9208

| Kind | Item | Owner |
|---|---|---|
| concept | capability admission, recipe catalog | tool-hub |
| concept | conversation | task-engine |
| concept | agent loop | harness-runtime |
| concept | outbox | shared |
| concept | credential lease | credential-broker |
| table | image_pins | spawn-controller |
| operation | spawn.PinWorkerImage | spawn-controller |

## Readiness

| Criterion | Named test | CI group |
|---|---|---|
| Catalog versions reject a changed digest and preserve the approved recipe | TestRecipeVersionRetainsApprovedDigest | unit-db |
| Worker, connector and Hermes calls follow the owned and denied paths | TestConnectorLifecycle, TestHermesPassportTools, TestTerminalOwnerApprovalMatrix | connectors, hermes, terminal |
| Channel bindings and durable delivery survive a restart | TestStackRestart, TestMockChannelThreeUsers | disrupt, hermes |
| Credential requests outside the calling service policy are refused | TestAcquireRefusesUndeclaredServiceReference | unit-db |
| Inventory, declared edges and decisions each have one owner | TestRepo, TestBroken | static |

Use the Hermes digest in deploy/hermes-image.ref and Docker with cgroupfs v2.
Keep the existing proof assignments until their CI scenarios pass.
