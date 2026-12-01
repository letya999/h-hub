# Passports and grants

Policy is the effective passports with one digest (rule 4). This
document describes the mechanism as implemented; the platform data
files themselves are owned in [ownership](ownership.md#spawn-controller).

## Layer chain

Settings and rights inherit through exactly one mechanism: the
passport layer chain. Six documents per layer — `stack`, `config`,
`models`, `workspace`, `tools`, `grants` — one format, one chain, no
second inheritance mechanism. The chain today is `platform -> user`;
it is an ordered list of roles in data, not a code constant, so new
roles (org, agent) join without a format change. A lower layer only
narrows the effective result of its parent.

The platform layer ships inside the spawn-controller binary together
with the `assistant` and `restricted` templates a space starts from.

## Leaf registry

Every passport leaf is one row in the embedded `registry.yaml`:
`path`, `class`, `consumer`, `effect`.

- **class** — how a lower layer may touch the leaf: `invariant` (not
  at all), `narrow`, `choice`, `user_data`, `keyset-narrow`.
- **consumer** — the one service that enforces the leaf.
- **effect** — what a change costs: `live`, `respawn`, `recreate`. An
  unproven `live` is applied as `respawn`; rows proven to apply live
  carry `proven: true` (`models.*`, `grants.allow`,
  `config.approvals.mode`).

A leaf not in the registry does not exist; a field enters the schema
only with its consumer.

## Compilation and digest

The operator chain is `SubmitLayers -> Preview -> Activate` with
`Rollback` and `Explain` beside it. Compilation reads complete layer
sets, cross-validates references and produces the effective spec with
one digest — sha256 of the canonical spec. Preview has no effects;
activation is one transaction.

Readers defend themselves against the spec: a schema version above
the reader's ceiling is refused (`TestSpecSchemaVersion`), an unknown
grant refuses activation and names the space and capability
(`TestUnknownLayerGrantIdentifiesSpace`), and runtime creation binds
the image to the spec digest (`TestSpecDigestBindsImage`).

## Grants and the capability catalog

Rights come only from `grants.allow` — unconditional capability names
from the single catalog `capabilities.yaml` embedded in
spawn-controller. A grant is exactly one name: no conditions, no
scopes. A tool cites capabilities from the catalog and cannot extend
it; a passport naming an absent capability is invalid.

The agent neither sees nor edits its grants (rule 5). The catalog and
the toolset registry are cross-checked at build time by the
capabilities gate, so a tool citing an unknown capability fails the
build, not the runtime.

Admission is evaluated at call time against the current digest: a
call without the grant is refused and the tool is absent from the
projection (`TestCapabilityTriples` walks the catalog with the
granted / not-granted / bypass triple; `TestGrantRevocation`
exercises revocation taking effect on the next call).

## Time and admission ownership

Time values are milliseconds in passports and seconds in owner-request
wire fields. The platform layer owns the default and upper bound of
`config.timeout_ms` (default 300000 ms); spawn-controller owns passport
validation and narrowing, and harness-runtime enforces the effective
runtime/model timeout. A user passport may narrow it down to 1000 ms;
extending it beyond the platform value is invalid.

Owner-request TTL is owned by tool-hub: default 120 seconds, maximum
300 seconds, machine ceiling 600 seconds. Task-engine owns the job
waiting state but adopts the deadline reported for the owner request,
never inventing a second human-answer deadline. Job queue, execution
and stall deadlines stay task-engine runtime semantics and are not
passport-tunable. Admission ceilings are task-engine platform constants:
32 non-final jobs per owner and 64 running job machines cluster-wide.
