# Apply connector credentials at their approved boundary

Status: accepted (owner decision, 2026-12-03). Invariant `adr.credential-application.approved-recipient` in the [proof register](../docs/proof.md).

Extends [tool egress](2026-12-01-tool-egress.md) and [OCI credential delivery](2026-12-01-oci-credential-egress.md). Tool-hub admits the operation and egress-gateway validates the actual recipient, method or operation and route against the reviewed binding. An isolated OCI worker receives a placeholder or bridge address. The real material travels from the broker to the declared egress operation and reaches the approved peer. Egress exposes reviewed response fields and sanitized errors, dropping reflected material or refusing the response if safe projection is unavailable.

A separately reviewed CLI under `/usr/local/libexec/hhub` receives selected fields by a JSON or bytes file at the recipe's relative path. Egress checks the installed executable digest before intake and each call. Each invocation gets a private tmpfs directory, a `0600` file and a bounded child process. Exit, error and cancellation remove the file. Startup clears interrupted invocations.

Egress applies mTLS and RFC 9421 Ed25519 signing on the reviewed route. mTLS uses Go TLS 1.3 and checks the server name and trust chain. The recipe may require `X25519MLKEM768`. PEM uses the standard library. PKCS#12 uses SSLMate `go-pkcs12` v0.7.4 for modern encrypted bundles. Signing uses the `crypto.Signer` boundary. Non-exportable keys stay with the configured signer.
