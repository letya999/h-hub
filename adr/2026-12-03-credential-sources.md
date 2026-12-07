# Resolve secrets through configured keyring sources
Status: accepted (owner decision, 2026-12-03). Invariant `adr.credential-sources.selected-backend` in the [proof register](../docs/proof.md).

Use SQLCipher by default and keep the optional system keychain backend in v0.1. Credential-broker owns
source resolution for approved bindings and registered items. The optional headless backend runs GNOME
Keyring 42.1-1+b2 on pinned Debian Bookworm, with pure-Go godbus v5.2.4 at the broker. Only the broker
reaches the dedicated login collection over its private Unix D-Bus socket. The sidecar has no network
and reads its unlock credential from a separate installation file. Managed material remains
envelope-sealed in transit and in the collection. External material is validated against the reviewed
fields before issue.

Enable `deploy/compose-keyring.yaml` with `HHUB_KEYRING_UNLOCK_FILE` and `HHUB_KEYRING_SOURCES_FILE`.
The registry contains `managed` (the default for new non-OAuth intake), `secret_service` (name to
socket), and `external_managed` (alias to `source`, `item`, `owner`, `space`, `provider`, `purpose`).
Existing accounts and OAuth retain their sources. Register external field objects with attribute
`hhub-external-id` and use the alias as `ExternalRef` in the paired submission. A managed version begins
in `writing` with a sealed retry intent. The broker checks the stored envelope at stable `hhub-version`,
transitions to `staged`, and clears the intent in the same transaction. Verification publishes the
version. Locked, missing, and unavailable have distinct errors. The selected source remains
authoritative until its owner changes it. Locked, missing or unavailable material stops issue without
fallback.

Discarding an unpublished managed version records a cleanup effect in the same transaction. Broker
serializes cleanup with writes for that backend and retries on unavailability. The [Secret
Service](https://specifications.freedesktop.org/secret-service/latest-single/#org.freedesktop.Secret.Item.Delete)
delete must leave the stable `hhub-version` item absent before the effect is complete. Published
versions and external items are outside this cleanup.
