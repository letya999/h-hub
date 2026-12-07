# Expose bounded actions with matching schemas

The model-facing schema and the executor enforce the same input constraints
for each bounded user action. Connector admission and effects follow the
[connector lifecycle](2026-11-30-connector-catalog.md).

Invariant `adr.agent-tool-contract.shape-parity`.
