# Erase forgotten memory from active storage

Status: accepted (owner decision, 2026-12-03). Target design.

Forget and purge use the exact-byte owner proposal. Delete affected facts, derivatives and operation bodies, then replace the vault with a fresh single-commit repository and remove the old repository. Block affected reads until erasure finishes. Keep scoped source fingerprints without text to block re-extraction and reapply erasure before a restore can serve older data.

Confirm completion only after active copies are removed. Report the configured backup expiry when the installation publishes it. Otherwise state that the expiry is unknown. Retained backups and storage-level remnants follow the deployment retention policy. Invariant `adr.memory-erase.no-resurrection`.

Source purge binds the exact active descendants of a run or conversation and removes them in one Git operation. Task-engine attests the originating conversation. Retain a scoped source fingerprint so queued extraction and restored snapshots cannot reintroduce contents. For older facts without conversation provenance, require their source run.
