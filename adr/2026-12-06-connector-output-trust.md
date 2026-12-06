# Connector output and subsequent actions

Invariant `adr.connector-output-trust.explicit-approval`. Harness-runtime labels connector output, bounds and scans errors, and emits owner requests only on tool-hub authority. Tool-hub records taint by run and job so approval resumes retain it. Subsequent writes and external calls lacking a reviewed read capability require explicit approval even in auto or bypass mode. Approval shows complete inputs and binds owner, space, job, passport, tool and arguments. Unsafe or oversized inputs are refused.
