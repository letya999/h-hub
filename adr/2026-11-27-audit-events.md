# Keep audit evidence at the deciding service

The service that makes a decision records its audit evidence and owns retention for that evidence.

Tool-hub retains settled connector attempts and removal receipts for 30 days.
Unfinished cleanup keeps its supporting records until it settles.

Invariant `adr.audit-events.retention-boundary`.
