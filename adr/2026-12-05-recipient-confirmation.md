# Confirm recipients from reviewed facts only

Status: accepted (owner decision D5, 2026-12-05). Extends [unbranded recipient confirmation](2026-12-05-unbranded-recipient-confirmation.md).

A source trust level is a second axis and still cannot prove that a credential recipient is the approved one. The exact recipient authority is therefore confirmed from facts inside the reviewed recipe. Provider facts may relax explicit confirmation only when their reviewed hosts contain that exact authority; every other recipient requires the user's explicit confirmation.

No source identity, namespace or registry rank bypasses the check. Egress continues to enforce the same approved authority and operation when the credential is used.
