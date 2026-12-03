# Govern explicit memory writes and extraction

Status: accepted. Target design.

`memory_remember` requires a user turn and `memory.capture`. Append a fact directly to a topic if the turn has no untrusted network or connector output. Route tainted turns to inbox. The adapter guides the model to search first and retain durable preferences and corrections. Reject secrets, task progress and transcripts before any durable write.

Task-engine emits a user-turn completion event. Memory-hub extracts once per run through model-gateway under a spend ceiling, prioritizes user corrections and admits eligible structured candidates to inbox. `hubctl memory tidy` evicts expired candidates, promotes verified exact user quotes, sends one owner digest for the rest, reports duplicate and contradictory facts, enforces budgets and compacts. Changes to existing facts and all pinned writes require an exact-byte owner proposal. Decline or expiry allows a new proposal. Invariant `adr.memory-write.user-authority`.

The memory passport enables model extraction with `config.memory.extract_tokens`. A zero ceiling disables extraction. Task-engine sends only the completed user turn after checking the current grant. The model receives a bounded request through model-gateway, and verified source quotes are recorded by hash.

An operator invokes tidy for an explicit owner, space and existing owner conversation. Tidy applies the current memory passport. Automatic promotion requires the fact bytes to match the verified source quote hash. The owner digest asks about remaining candidates. Normal proposals govern subsequent edits and pinned writes.
