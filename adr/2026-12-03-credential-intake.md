# Render one-time credential forms from the approved schema

Status: accepted (owner decision, 2026-12-03).

Tool-hub supplies the approved recipe and credential field schema. The model returns presentation JSON containing references to approved field IDs and labels, their grouping and order. A deterministic h-hub renderer validates the projection, falls back to the recipe, and shows the reviewed recipient and rights. The approved recipe determines fields, types, requiredness and sensitivity. OAuth URLs and form actions come from validated server state.

This supersedes the Telegram Mini App as the secret entry surface. Channel-hub verifies the recipient and hands off to a first-party HTTPS ingress page with only h-hub form code. Credential-broker binds the expiring one-time submission to the user, space, revision and action. Pairing and the persisted schema determine accepted input. The trusted page encrypts input to a broker-authenticated, request-bound public key using a standard construction. Ingress relays only ciphertext. Broker verifies the binding, consumes the request, seals the material and returns status. The page and delivery of the broker key are trusted.

Invariant `adr.credential-intake.paired-schema`. See the [proof register](../docs/proof.md).
