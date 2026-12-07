# Run reviewed CLI and SSH command recipes
Status: accepted. Evidence in the [proof register](../docs/proof.md).

Tool-hub reviews an argv template with JSON Schema parameters, explicit credential fields, peer bindings and time and output budgets. Expand validated parameters as argument data. CLI runs in a worker with [sealed delivery](2026-12-06-connector-plane.md) and [proxy routing](2026-12-06-connector-plane.md). For SSH, egress pins host, port, user and host key and runs one reviewed command using the [user key binding](2026-12-03-ssh-connector-key.md). Return bounded stdout, stderr and exit status. Retire provider-specific git reads and the SSH clock fixture. Invariant `adr.command-recipes.bounded-call`.

The SSH adapter uses the repository's pinned `golang.org/x/crypto` and JSON Schema libraries. It authenticates in memory and allows one command without a PTY, forwarding or request-selected program. An argv placeholder consumes one declared string parameter. Private peers additionally require the exact host and port in installation configuration.

A CLI recipe pins the OCI image and schema. The isolated worker validates arguments and accepts one execution per generation. The controller compares the canonical program when reclaiming a worker. Previously admitted commands using a platform Git credential require a new reviewed recipe and connection. For read-only Git HTTP, review the exact refs and HEAD routes and project only the Git advertisement. An installed recipe approval records the catalog reference and digest, which tool-hub checks when consuming approval.
