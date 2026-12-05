# Store each recipe axis once and derive its dependents

Status: accepted (owner decision D3, 2026-12-05). Supersedes the stored credential access copies in [typed connector access](2026-12-04-typed-connector-access.md) and the duplicate binding form in [credential application](2026-12-03-credential-application.md).

Application is the fact the recipe declares. Authentication kind, delivery kind, executor and what the user must supply are consequences of application, transport adapters and field shape. Storing those consequences needs consistency validators and still permits drift; deriving them in one function makes the drift impossible.

Saved recipes that carry the old duplicate form receive the store ADR's clear refusal and require a new review. No second decoder is kept.
