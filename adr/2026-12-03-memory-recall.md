# Recall memory as scoped run data

Status: accepted. Target design.

Bind one pre-turn recall to the admitted task-engine run. Return pinned facts, generated
path-and-summary navigation and thresholded top-k facts from topics. Rank with BM25, bounded recency and
use signals and [Snowball v0.10.0](https://github.com/kljensen/snowball/releases/tag/v0.10.0) RU/EN
stemming. A recall failure emits a marked empty block and the turn continues.

Pass memory in a data block separate from the user text and system instructions. `memory_view` and
`memory_search` require current `memory.search`. Cite paths and count their use. Treat remembered
content as potentially stale. Invariant `adr.memory-recall.run-projection`.

The adapter sends resolved facts as a tool result linked to an adapter-generated call. Keep the user and
system messages free of recalled content. A failed recall yields a marked empty result and the turn
continues. Invariant `adr.memory-recall.context-data`.
