# Separate rendered runtime files from workspace data

Workspace data and runtime renders have separate storage and owners. Runtime replacement and restore preserve workspace bytes at the declared restore point.

Invariant `adr.space-ownership.workspace-survives-restore`.
