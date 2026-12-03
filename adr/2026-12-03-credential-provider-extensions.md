# Add credential provider adapters against concrete use cases

Status: accepted (owner decision, 2026-12-03).

Phase 18 keeps the delivery, signer and source boundaries in [credential application](2026-12-03-credential-application.md) and [credential sources](2026-12-03-credential-sources.md). SQLCipher and Secret Service cover local sources. Registered transports include STDIO, Streamable HTTP and legacy SSE. Admission checks the supported method and delivery before intake.

Defer additional keychains and remote vaults, WebSocket, FD or helper channels, and non-exportable remote signers until a reviewed recipe requires one. Every addition must prove the exact consumer or recipient, clean refusal when the adapter is unavailable, and a canary test on its actual delivery path. For a remote signer, show that the private key stays at the provider under both success and failure.
