# Share credential verification outcomes across service edges

Status: accepted (owner decisions D1 and D6). Invariants `adr.credential-verdict.typed-result` and `adr.credential-verdict.awaiting-decision` in the [proof register](../docs/proof.md).

Egress classifies protected probes as authenticated, confirmed, needs-field, insufficient-rights, rejected, review-required, unavailable or uncertain. An MCP probe can establish authentication. A recipe with reviewed account proof requires confirmation of that account. The result carries only the bounded account evidence or known field required by the outcome. Broker checks the current attempt and the reviewed proof before publishing. The same outcome enters audit. Operational tool success retains its distinct audit value. SSH verification runs the reviewed command with fixed parameters under the pinned account and host key.

An unknown effect waits for the owner within a deadline. A safe probe can retry with the staged credential. An unknown one-time code exchange requires a fresh login. Discard or expiry erases the staged material and retains the prior verified version and audit evidence.
