# Deadline connector attempts by stage

Status: accepted (owner decision D8, 2026-12-05). Extends [connector attempts](2026-12-04-connector-attempt.md).

One attempt lifetime cannot describe unlike waits: image preparation, credential form submission, owner review and verification have different actors and failure costs. Each waiting state therefore carries the deadline of its stage rather than a single attempt timeout. The machine records the deadline and next actor on every transition, and expiry is a durable transition of the same machine.

A stage deadline is not hidden retry policy. Retry remains an explicit owner action when the machine permits it.
