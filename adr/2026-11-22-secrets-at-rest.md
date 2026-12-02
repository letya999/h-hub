# secrets at rest: AES-256-GCM seal, KEK file outside volumes

Status: accepted (owner decision, 2026-11-22).

Use `shared/seal` AES-256-GCM for identity signing seeds and credentials. Bind `purpose + kid` as authenticated data so sealed blobs cannot move across purposes or keys. `hubctl init` writes the 32-byte KEK outside Docker volumes and services load it by path. A sealed value contains nonce and ciphertext.

Installation backups contain the KEK and SQLCipher key for complete recovery. Protect the complete bundle outside the repository, following the [keyring recovery target](2026-12-03-keyring-recovery.md). Storing the KEK with the live data would place it in ordinary data copies. Separate crypto dependencies add no benefit here.

## Invariants

- adr.secrets-at-rest.gcm-aad — `TestRoundTrip`,
  `TestWrongPurposeOrKidFails`, `TestWrongKeyAndTamperFail`
- adr.secrets-at-rest.no-plaintext — `TestNoPlaintextLeak`
- adr.secrets-at-rest.kek-file — `TestLoadRejectsBadLen`
