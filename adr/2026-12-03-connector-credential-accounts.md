# Bind connector instances to reusable private accounts

Status: accepted (owner decision, 2026-12-03). Target design. Evidence in the [proof register](../docs/proof.md).

Extends [reference-scoped leases](2026-11-27-broker-leases.md) to connector accounts. Bindings confer no passport grants. Credential-broker owns reusable accounts, versions and per-connector bindings. A private credRef identifies a record. A binding authorizes an owner and space, admitted connector instance and recipe digest, named requirement, recipient and operation. Broker checks account compatibility by provider and purpose, then reads current rights and binding from their authorities, and issues a short lease for the selected fields and concrete version to the declared consumer. A public recipe carries schema and requirements.

Allow the same owner to bind one compatible account to two independently approved connectors. Compatibility uses the provider authority, authentication kind and approved field shape. A paired open form may list eligible accounts in its owner and space. Selecting one still requires verification at the new recipient. Revoking one binding prevents its new uses and preserves the published account version. Replacing a recipe digest requires a new binding decision. Migrate each existing request-scoped input to its own account without granting a different connector access. Local lease expiry, binding revocation and upstream token revocation have separate outcomes.

Invariant `adr.connector-credential-accounts.independent-binding`. See the [proof register](../docs/proof.md).
