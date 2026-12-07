# Vision

This is the one document that describes intent rather than the built
system. Every other document describes what exists; a feature not on
this page does not exist (rule 1). Changing this page is an owner-only
decision in its own commit. It condenses the design-archive blueprint
sections 1 and 10; where they disagree, this page is the product truth
and the blueprint is the reasoning archive.

## What h-hub is

A security, control and reliability layer over AI assistants —
harness-agnostic, Hermes first — for several equal users. Hermes
thinks; h-hub makes it safe and reliable. Channel 0.1 is Telegram.
One host, Linux, Docker, Postgres, ru/en.

Multi-user operation is a criterion from day one: target 3+ users, no
hard ceiling, no role inequality. Installation administration is local
operator commands, not a hosted service.

What h-hub is not: the anti-pattern of v0 was foreign products in the
core — hosting, DNS/TLS, media, browser automation, microVM, an
identity provider. The control layer itself was not the mistake; the
embedded products were.

## Versions

- `0.0.x` — incremental implementation of this vision.
- `0.1.0` — the vision accepted by live work of 3+ users.
- `1.0.0` — a live company of 10+ users.

"v1.0" below means the target vision, not the first release. Success
is measured against v0 by subtraction: tens of thousands of lines
instead of ~217k, a handful of always-on services instead of ~20
containers per space, ~50-60 wire operations instead of ~200, a short
glossary with one owner per term.

## In v1.0

- Telegram conversation with durable jobs and receipts; an ordered
  per-conversation queue and a stop button (no steer, no interrupt);
  `uncertain` outcomes surfaced to the initiating user with buttons.
- One owner-request mechanism (question, choice, approval, form); the
  addressee is the user whose action is asked.
- Tools closed by default — including native harness tools — and opened
  by passport; admission by grants; toolset -> executor -> provider; a
  reviewed MCP and CLI from GitHub, OCI, MCP registries or direct URLs.
  Build a pinned recipe for owner approval. Slack and Google Workspace use
  OAuth. Personal Telegram uses QR and optional 2FA. Web search through
  a provider; SSH by grant; one terminal worker for PTY, REPL, long-running commands,
  freeze/reclaim and the Go, Python, Node.js and Rust toolchains.
- Memory: vault, ingest, BM25, governed writer, pre-turn context,
  consolidation by system assignment.
- Proactivity: assignments (schedule, poll, signed webhook, gates with
  sandboxed scripts, assignment folder) under a user attention budget.
- Secrets outside the model plane with paired forms, reusable private connector accounts,
  scoped egress, encrypted storage and Linux system keychain support.
- Model path: model-gateway is the only exit to models, with spend
  ceilings and `models` passport routes; real LLM through CLIProxyAPI.
- An extension mechanism at declared points; `hubctl` a thin contract
  client.

Boundaries: six network zones (control, agent, edge, secret, egress,
space) with declared edges; one public entry ingress-gateway; one tool
exit egress-gateway; one model exit model-gateway; ingress and egress
stateless, model-gateway keeps its own spend database; gateways run in
several copies; one postgres:17-alpine container with one database and
role per stateful service; credential-broker on its own SQLCipher
volume; CGO only in credential-broker.

## Consciously deferred past v1.0

The return of any item is an owner decision only, on top of a green
core, with its own e2e and an update of this page in the same change.

- Model catalogs, UI model selection, team quotas, response cache.
- Deep research, SSH shell and tunnel,
  incident replay, a Prometheus/Grafana stack, native-subagent
  delegation.
- A second database server or dialect beyond Postgres plus the
  broker's SQLCipher.
- Launch backends beyond Docker (process, K8s, microVM, Kata, gVisor),
  installation profiles, a trusted flag.
- A second channel (Slack), Telegram webhook, group chats, guests,
  org/team sharing, human RBAC.
- hosting, exposure, DNS/TLS, media, STT/TTS, browser automation, a
  second harness.
- A model-judge in gates, long-wait streaming.
- Conversation steer and interrupt, document conversion, context
  editing, named sessions.
- Team-shareable connectors and git-installed skills.
- External memory providers and mirrors, replay/import, org-brain,
  vector search.
- Additional narrowing on top of unconditional capabilities includes egress site and SSH host allowlists.
- Dependency license scanning (first external publication), locales
  beyond ru/en.
