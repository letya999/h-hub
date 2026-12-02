# Resolve secrets through configured keyring sources

Status: accepted (owner decision, 2026-12-03). Target design. Evidence in the [proof register](../docs/proof.md).

Use SQLCipher by default and ship Linux Secret Service support with the keyring. The installation registers source instances and configures least-privilege access. Credential-broker owns resolution and restricts it to registered records and approved bindings. Only the broker-side identity can reach the dedicated Secret Service collection. The same boundary can admit future Vault, cloud and native keychain adapters.

Support linking a registered item and writing broker-managed items. Managed writes use a stable per-version item identifier and publish only after verification. An adapter declares which operations and version selectors it supports. A mutable external reference requires an explicit external-managed mode. Report locked, missing and unavailable sources as scoped failures. A configured source stays authoritative until the owner changes it.

Invariant `adr.credential-sources.selected-backend`. See the [proof register](../docs/proof.md).
