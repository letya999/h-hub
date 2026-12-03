# Recover keyring data and permissions together

Status: accepted (owner decision, 2026-12-03). Invariant `adr.keyring-recovery.coherent-restore` in the [proof register](../docs/proof.md).

The installer holds the recovery identity outside the installation backup. Provision `recipient`, `identity` and the trusted installation `operator.pub` in `HHUB_RECOVERY_DIR`. `just backup` consumes the recipient only, stages in bounded tmpfs and publishes a streaming age v1.3.1 bundle with an Ed25519 signature. It checkpoints catalog, grants and broker data while connector writers are paused. Keep the recovery identity and trusted public key with the operator.

Fence source writes at cutover and obtain `just recovery-evidence` from the original broker. Evidence names the encrypted backup digest, expires in five minutes and matches live catalog pins, binding, account, version and grant. Restore checks the signature, pinned images and catalog in fresh volumes. The broker closes unfinished and uncorroborated bindings before serving leases. A compatible external source must still resolve; otherwise the binding requires relink.

`just restore-drill` reports the restore point, elapsed time and upper bound on the possible loss window. Lossless recovery of acknowledged writes requires an independent durable copy. The existing memory erasure check still needs its authoritative source.
