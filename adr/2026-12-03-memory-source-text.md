# Derive facts from explicit memory sources

Status: accepted (owner decision, 2026-12-03). Target design.

The vault stores concise facts from explicit writes and governed extraction of user turns. Conversation transcripts stay with their current owner. Extract only from eligible original user-turn data. Exclude recalled memory, secret material and system or proactive runs. Use provenance to trace an extracted fact without copying whole messages to the vault. Invariant `adr.memory-source-text.derived-facts`.
