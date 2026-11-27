# Keep program sources in the workspace and build inside the worker

Records the current files-plus-shell workflow. Owner decision pending on persistence promised by the phase 14b brief.

## Context

Phase 14b describes script tools, `scripts/.bin` shims and a source-hash build cache. Its status report records a later workflow. The production registry and worker mounts answer which one an agent can use today.

## Decision

Use the file tools to store source under a writable passport root. In the default layout `files/` maps to `/workspace/files`. Build or run it through `terminal_exec` under the same approval, time, memory and network limits. The image provides Python, Node with TypeScript stripping, Go and Rust. Use bundled tools and offline cache contents. The compiler's exit status and bounded output govern success.

`/workspace/bin` is first on the terminal's PATH. It is a 64 MiB worker tmpfs. `/cache` is another tmpfs with the Go, Cargo, uv and npm cache paths. Installed executables and cache entries can disappear on worker retirement. A program that must survive can keep its sources and authorized build output in a writable space mount. The current API provides neither managed `scripts/.bin` shims nor a persistent revision-keyed compile cache.

Before changing that contract, choose which artifacts must survive an idle-worker replacement and who owns eviction. Verify all four toolchains from the published registry through a fresh worker, a second invocation and a replacement worker.

## Rejected

Four new script-management tools would duplicate file operations and shell execution. Promising persistent binaries from tmpfs would make an intermittent failure part of the user workflow.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.workspace-scripts.worker-replacement` — Replacing a terminal worker must preserve workspace sources and expose the documented lifetime of its binaries and compiler caches.

[14b brief](../docs/phases/14b-brief.md), [implementation record](../docs/phases/14b-status.md), [worker mounts](../services/spawn-controller/internal/backend/worker_spec.go), [terminal environment](../cmd/cellinit/internal/cellinit/terminal_linux.go), [model-facing workflow](../services/tool-hub/internal/svc/platform/toolsets.yaml).
