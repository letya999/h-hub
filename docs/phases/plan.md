# Phase plan

[Vision](../vision.md) defines scope. [Ownership](../ownership.md) defines
placement. Each phase has one brief, a green CI result, independent review
and a report in its PR. Historical briefs and reports remain in Git.

| Phase | Scope | Release |
|---|---|---|
| S1 | Preserve and consolidate 15a skill files and 16 connectors | — |
| S2 | Publish ownership, decisions, proof and phase gates | — |
| S3 | Build once, parallelize CI, add fast local and targeted e2e recipes | — |
| S4 | Align implemented service boundaries with the ownership map | — |
| S5 | Real MCP and CLI, live integrations, 14b evidence and deferred proof review | v0.0.16 |
| 17 | Memory-hub and governed vault operations | v0.0.17 |
| 18 | Public catalog link to an approved OCI connector, then egress, remote MCP and CLI, SSH by grant and package recipes | v0.0.18 |
| 19 | Ingress, verified forms and user secrets | v0.0.19 |
| 20 | Proactive-engine, assignments and attention budget | v0.0.20 |
| 21 | Hardening, elapsed-time checks and real-user acceptance on published digests | v0.1.0 |

## First phase 18 increment

A linked Telegram user sends an MCP Registry or ToolHive entry link. The
service reads the catalog at request time and offers the exact OCI image for
confirmation. A confirmed image runs in the connector sandbox, and the
assistant calls one of its tools. The live test starts with a public entry
absent from the installed catalog. No per-image project file is required.

Start with public stdio containers requiring no network, secrets or workspace
mounts. Store the reviewed version and image digest in the existing tool-hub
catalog. Refuse unsupported launch requirements and changes to a reviewed
version. A catalog entry offering a remote address uses the subsequent remote
MCP path.

## Prior proof assignments

| Phase | Recorded scope |
|---|---|
| 14c | Historical ownership and proof assignments. S5 reviews outstanding rows against CI evidence and owner decisions. |
| unscheduled | Persona editing remains outside the current phase sequence. Its invariant has no assigned delivery phase. |

Add a phase insertion here in the same change. A changed proof assignment
requires an owner decision. Phase 21 includes the live-user and elapsed-time
criteria for v0.1.0.
