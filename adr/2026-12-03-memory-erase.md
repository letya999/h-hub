# Erase forgotten memory from active storage

Status: accepted (owner decision, 2026-12-03). Target design.

Forget and purge use the exact-byte owner proposal. Delete affected facts, derivatives and operation bodies, then replace the vault with a fresh single-commit repository and remove the old repository. Block affected reads until erasure finishes. Keep scoped source fingerprints without text to block re-extraction and reapply erasure before a restore can serve older data.

Confirm completion only after active copies are removed. Report the configured backup expiry. Retained backups and storage-level remnants follow the deployment retention policy. Invariant `adr.memory-erase.no-resurrection`.
