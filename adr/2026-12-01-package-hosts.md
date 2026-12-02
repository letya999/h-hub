# Build tools only from reviewed package locks

Status: accepted. [Extended packaging target](2026-12-03-connector-recipe-contract.md).

Spawn-controller fetches locked packages through egress, verifies the lock and builds offline with a platform template and pinned base. Record one image per build key and reuse its pin at runtime. A changed lock or base requires review. Invariant `adr.package-hosts.reviewed-build`.
