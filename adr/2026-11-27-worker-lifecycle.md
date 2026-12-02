# Fence worker leases by generation

Bind leases to the worker generation. Freeze only idle leases and resume a quiet session in the same generation.

Invariant `adr.worker-lifecycle.freeze-only-idle`.
