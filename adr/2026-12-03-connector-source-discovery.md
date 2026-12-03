# Defer automatic connector discovery and builds from arbitrary source

Status: accepted (owner decision, 2026-12-03).

The [recipe contract](2026-12-03-connector-recipe-contract.md) accepts pinned catalog artifacts and operator-reviewed declarations. The [package boundary](2026-12-01-package-hosts.md) also supports approved Git commits with declared locks and a pinned build environment. Use these paths when the source cannot supply the required facts.

Defer normalizers for arbitrary repository metadata and automatic derivation of build plans. Reopen with representative repositories from which the needed facts can be extracted without sending README content, configuration values or secret defaults to the model. Require evidence that a missing fact stops admission and that two isolated builds of the chosen source produce the same pinned result without runtime secrets.
