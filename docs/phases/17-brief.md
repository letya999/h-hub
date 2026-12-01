# Phase 17 · Governed memory

## Scope

Save, search, update and forget confirmed facts in Telegram. Show the proposed
change before confirmation. Use approved memory on later turns of the same
conversation. Implement the [memory authority ADR](../../adr/2026-12-01-memory-authority.md)
and include the vault in backup and restore. Retire the unused `/vault` workspace
mount declaration. Keep the path reserved against user mounts.

Public connector links and egress belong to phase 18. Scheduled consolidation
belongs to phase 20. A vault editor, memory import, external providers and vector
search are outside this phase.

## Owners

Ownership base: 35b6ede6cbd0e84a9afc595b75d6c169c94c2ef1

| Kind | Item | Owner |
|---|---|---|
| concept | vault, memory proposal | memory-hub |
| table | `vault_heads`, `memory_proposals`, `memory_revisions`, `memory_terms` | memory-hub |
| volume | `memory-vault`, `keys-memory-hub` | memory-hub |
| operation | `memory.Stage`, `memory.Publish`, `memory.Recall` | memory-hub |
| operation | `toolhub.MemoryContext` | tool-hub |

## Readiness

| Criterion | Planned test | CI group |
|---|---|---|
| Confirmed save, explicit search and pre-turn recall in one conversation | TestMemorySavedAndRecalledInSameConversation | hermes-channel-b |
| Decline, expiry, altered preview binding and stale base leave published memory unchanged. A repeated click publishes once | TestMemoryRejectsUnconfirmedOrStaleRevision | hermes-channel-b |
| Missing grants hide tools and deny direct calls. Foreign owners, spaces and revoked grants get no recall | TestMemoryScopeAndRevokedGrantsDenyAccess | hermes-channel-b |
| Confirmed edit and forget update future recall, including old tool references | TestMemoryEditAndForgetChangeFutureRecall | hermes-channel-b |
| Recognized secrets leave no proposal, file or event | TestMemoryRejectsSensitiveIntake | unit-db |
| Restart after file install delivers one revision and receipt. Hash mismatch stays uncertain | TestMemoryPublicationRecoversAfterFileInstall | unit-db |
| Rebuild restores the same scoped ranking and rejects missing published bodies | TestMemoryIndexRebuildPreservesRanking | unit-db |
| Backup and restore preserve confirmed recall and forgotten entries stay hidden | TestMemoryRestoreRebuildsApprovedRecall | disrupt |

Use the [digest-pinned Hermes image](../../deploy/hermes-image.ref) with the
scripted model and mock channel, and the Postgres image pinned in
[Compose](../../deploy/compose.yaml). Use real service containers and volumes.
The PR report links passing CI jobs and records a fresh review verdict.
