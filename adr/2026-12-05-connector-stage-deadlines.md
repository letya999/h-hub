# Deadline connector attempts by stage
Status: accepted (owner decision D8, 2026-12-05). Extends [connector attempts](2026-12-04-connector-attempt.md).

The machine records a deadline and next actor for each stage. Building gets six minutes, the form four, review three, and other stages two, all capped by the approved attempt. The FSM deadline limit would also retain the earlier stage deadline, so transitions arm an explicit deadline for the next stage. Expiry is a durable transition.

A stage deadline is not hidden retry policy. Retry remains an explicit owner action when the machine permits it.
