# Publish approved memory through memory-hub

## Context

The [owner decision](../docs/decisions.md) assigns vault revisions and publication
to memory-hub. Phase 17 gives the existing memory grants a real consumer. A fact
saved in Telegram must be available in the next turn of the same conversation.
Telegram delivery, Hermes history and the search index have different lifetimes.

## Decision

Memory-hub owns one logical vault per space. Memory operations are scoped by the
owner and space in verified run claims. Tool-hub admits each operation against
the live passport and calls memory-hub through authenticated service edges.
The model supplies text and entry IDs. The server supplies the scope, paths and
origin (job, run and source kind). Capture requires an authenticated user turn.

`memory.capture` stages an append. `memory.propose` stages an add, replacement or
forget operation with its base revision. Both return a durable receipt and use
the existing owner request for the exact text to be added, changed or forgotten.
Recognized secrets and credential references are rejected before staging,
event creation or logging. A model call can only stage a change. The localized
preview binds the signed-in owner's answer to the frozen proposal and base.
Tool-hub consumes the answer and enqueues publication in one transaction.
Before a new publication, tool-hub rechecks the grant and memory-hub verifies
the bound scope, proposal hash and base. Expired, declined and stale requests
leave the published vault untouched. Telegram reports the outcome of the
publication, and a repeated click returns the existing outcome.

Approved revisions are immutable Markdown records on memory-hub's private
volume. Postgres holds the published head and a replayable publication intent.
Memory-hub checks the base and reserves the publication with its operation ID.
It durably installs the file by atomic rename on the same volume, then advances
the head and recall projection in one transaction. Retry with the same ID
verifies the file hash before finalizing. An ambiguous write enters `uncertain`.
Forget publishes a tombstone. Restore verifies published files against their
recorded hashes and rebuilds the index. Unpublished files stay out of recall.

`memory.search` returns up to five results within 4 KiB total, with source and
revision references. Both the write payload and confirmation preview are bounded.
One rebuildable BM25 index ranks approved, current records using statistics
from the authorized scope. Harness-runtime uses the same recall through tool-hub
for each admitted user turn. It pins the selected references for that run and
checks live rights and visibility before resolving them. Hermes history keeps
memory tool references instead of raw recall results. The model receives the
resolved text as source data. Forget hides future recall, including through old
references. Messages already delivered follow conversation retention.

## Rejected

- Git as runtime revision authority. Git and Postgres would both track
  publication, and running Git adds a dependency and another recovery boundary.
- PostgreSQL as the only storage for Markdown bodies. The private vault volume
  would have no role and the planned file-backed vault would disappear.
- A native Hermes memory store or a vault mount in the agent workspace. Either
  gives the harness an independent route around admission and forget rules.

## Invariants

- `adr.memory-authority.confirmed-revision` — A refused, expired or stale
  proposal cannot change the published vault. Planned proof: mock-channel e2e.
- Search and pre-turn recall apply the same scope, grant and visibility checks.
  Planned proof: mock-channel e2e for cross-space access and live revocation.
- Restart between file install and head advance publishes at most once.
  Planned proof: fault-injected database and vault integration test.
