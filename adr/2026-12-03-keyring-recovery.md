# Recover keyring data and permissions together

Status: accepted (owner decision, 2026-12-03). Target design. Evidence in the [proof register](../docs/proof.md).

Extends [coherent release recovery](2026-11-27-release-recovery.md) to keyring data and rights. The installer owns backup and recovery keys. Use [the sealing policy](2026-11-22-secrets-at-rest.md) for broker material. Encrypt the recoverable bundle containing broker snapshot, metadata and recovery material under a separate key stored outside the bundle. Report the recoverable point and elapsed restore time. When an external source owns material, restore its compatible item or mark the binding as requiring relink.

Restore into fresh volumes and check recipe pins, accounts, versions and permissions together. Before serving leases, reconcile revocations newer than the snapshot from trusted evidence. If those decisions cannot be established, require reauthorization for the affected bindings. Document the possible loss window of a single-host restore. Lossless recovery of acknowledged writes would require an independent durable copy.

Invariant `adr.keyring-recovery.coherent-restore`. See the [proof register](../docs/proof.md).
