# Compile six passports into one space policy

Records the phase 8 compiler and the phase 9 admission boundary. Owner review pending.

## Context

A run can outlive a policy edit. Its launch digest must remain intelligible while services apply the current space policy to new calls.

## Decision

Spawn-controller compiles `stack` (image, resources, owner), `config` (runtime settings and approvals), `models` (routes and budgets), `workspace` (layout, writable paths and authored files), `tools` (selection and executors) and `grants` (allowed capability names). The digest is `sha256:` over the compact JSON encoding of the typed effective document, including schema version, image and list order. It identifies content. Different authors or layer revisions can produce the same digest. The compiler writes version 2. The reader accepts versions 0 through 2, including older documents without a version, and rejects an unsupported version.

The shipped chain is `platform → user`. The operator controls the platform revision. An owner-scoped writer can edit its own space's user layer. `assistant` and `restricted` seed that layer at creation. Submitting a partial revision preserves omitted leaves. The registry checks an invariant, bounded value, choice, user data or key subset against the effective parent. Preview returns the candidate digest, confirmation recompiles under lock, and rollback reconstructs the recorded revisions and validates the digest again. Restoring an earlier composition uses rollback. Omitting an override does not reset it to inheritance.

Each leaf has a consumer and a change effect. A demonstrated live change applies on the next read, an unproved live change requires respawn, and a recreate can reset rendered files. Authentication, grant and layer documents stay on the control side. The model gets space instructions and the tools offered for that call.

## Rejected

A permanent template tier would let a template update silently change existing spaces. A digest computed from raw YAML would also change when an owner only reformats it.

## Invariants

Unit proof executed on this working tree. See the [proof register](../docs/invariants.md).

- `adr.effective-passports.schema-ceiling` — The reader refuses an effective spec with a schema version above its supported ceiling.

Implementation and checks: [compiler](../services/spawn-controller/internal/svc/compile.go), [leaf registry](../services/spawn-controller/internal/svc/platform/registry.yaml), [activation and rollback](../services/spawn-controller/internal/svc/layers.go), [schema test](../services/spawn-controller/internal/svc/spec_test.go#TestSpecSchemaVersion), [model-boundary test](../services/harness-runtime/internal/svc/model_context_test.go#TestModelReceivesOnlyCurrentToolNamesAndConversation). Existing trace includes `sys.passport-narrow` and `sys.passport-activate`.
