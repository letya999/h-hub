# Bind connector instances to reusable private accounts

Status: accepted (owner decision, 2026-12-03).

This extends the single-reference lease boundary to connector accounts. Credential-broker owns reusable accounts, versions and per-connector bindings. A private credRef identifies a record. A binding authorizes an owner and space, admitted connector instance and recipe digest, named requirement, recipient and operation. Broker checks account compatibility by provider and purpose, current rights and binding, and issues a short lease for the selected fields and concrete version to the declared consumer. A public recipe carries schema and requirements.

Allow the same owner to bind one compatible account to two independently approved connectors. Revoking one binding prevents its new uses. Replacing a recipe digest requires a new binding decision. Migrate existing request-scoped inputs without granting a different connector access. Local lease expiry, binding revocation and upstream token revocation have separate outcomes.

Invariant `adr.connector-credential-accounts.independent-binding`. See the [proof register](../docs/proof.md).
