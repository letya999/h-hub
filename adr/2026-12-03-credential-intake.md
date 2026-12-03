# Render one-time credential forms from the approved schema

Status: accepted (owner decision, 2026-12-03). Invariant `adr.credential-intake.paired-schema` in the [proof register](../docs/proof.md).

Tool-hub supplies the approved recipe and credential field schema. The model returns presentation JSON containing references to approved field IDs and labels, their grouping and order. A deterministic h-hub renderer validates the projection, falls back to the recipe, and shows the reviewed recipient and rights. The approved recipe determines fields, types, requiredness and sensitivity. OAuth URLs and form actions come from validated server state.

Channel-hub verifies the recipient. Public Telegram delivery supplies a first-party HTTPS link and a separate one-time pairing code in the linked private chat. A configured HTTP loopback origin uses an approval-bound fragment ticket. Both use one first-party renderer and a broker-owned schema. The trusted origin authenticates the form code and the broker key it serves.

The page encrypts field values with RFC 9180 HPKE base mode (P-256, HKDF-SHA256, AES-128-GCM). Associated data binds the request, approved schema, scope, revision and action. Ingress relays ciphertext. Broker verifies pairing and seals the material, consumes the form and removes its decryption key in the staging transaction. Existing credential versions and bindings survive the migration. Open legacy secret-entry forms expire and can be reissued.
