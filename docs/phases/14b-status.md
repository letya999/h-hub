# Phase 14b implementation status (working document)

Branch `phase-14b-terminal`. This file tracks what is done and the exact
remaining path. Delete it when the phase report replaces it.

## Verified live matrix (2026-11-27, hardened /exec path)

All rows ran in a manually launched hardened worker (network none,
cap-drop ALL, read-only rootfs, no-new-privileges, uid 65534) against
image `hhub-terminal-worker:14b`:

- bash pipeline `echo hello | rev` -> `olleh` — yes
- write /etc, /var — denied (rc 1); /workspace writable (rc 0) — yes
- `/run/hhub/generation` token unreadable from the child — yes (landlock)
- `unshare(CLONE_NEWUSER)` — EPERM via seccomp — yes
- TCP connect out — `Network is unreachable` — yes
- PTY interactive bash survives ctrl-c and keeps state — yes
- python script in `/workspace/bin` invoked by name in a pipeline — yes
- TypeScript via `node --experimental-strip-types` (node 22.23) — yes
- Go multi-file module with internal package -> `go build` -> bin/ — yes
- Rust cargo project with anyhow from the offline warmed registry,
  `cargo build --offline` in 1.2 s, binary in bin/ invoked by name — yes
- workspace persistence across execs — yes
- cross-language invocation in one pipeline — yes

Toolchain facts: CARGO_HOME=/cache/cargo (writable) with the registry
symlinked from the read-only image cache, seeded by cellinit at boot;
RUSTUP_HOME=/usr/local/rustup resolves the toolchain; gcc added for the
rust linker; GOCACHE/GOMODCACHE/CARGO_TARGET_DIR/UV_CACHE_DIR live on the
/cache tmpfs. npm and online pip/uv installs are unavailable by design
(network none); python stdlib + uv offline, node stdlib, go stdlib and
the warmed rust crates (serde, serde_json, clap, anyhow, thiserror) are
the offline ceiling.

## Design change: no script tools

Dedicated script_save/list/remove tools were removed. Research across
pi, codex, opencode and openclaw shows no harness has script-specific
tools: agents write code with file tools and run it in the shell.
The workflow contract moved into the terminal_exec description:
write sources with the files tools, build/run them in the terminal,
iterate on compile errors, install executables into workspace bin/
(first on PATH) for invocation by name.

## Done and committed

1. **Contract** (`contracts/worker/v1`): `command` (bash string) or `argv`,
   `pty`, `yield_ms`, `cols/rows`, timeout to 30 min, env widened to
   32 vars / 4 KiB with a narrowed reserved list. Session contract:
   `/write` `/read` `/close` `/list` with cursor reads, control keys
   (ctrl-c/d, enter, esc, tab), spill reads.
2. **cellinit terminal engine** (`cmd/cellinit/internal/cellinit`):
   - `terminal_linux.go` — one terminal implementation: exec with yield
     window returns `exited` result or `running` + session id.
   - `session_linux.go` — hardened spawn through `/proc/self/exe shim`,
     own process group (Setsid), PTY or pipe wiring, ring pump, group
     kill on cancel, zombie reaper for PID 1.
   - `ringbuf.go` — 1 MiB ring, monotonic cursor, missed/dropped.
   - `spill_linux.go` — bounded 10 MiB spill file per session in /tmp.
   - `pty_linux.go` — raw ptmx/pts PTY, no external deps.
   - `harden_linux.go` — shim: loads `/run/hhub/hardening.json`
     (fail-closed), raises oom_score_adj +900, applies Landlock
     (ABI checked, RW policy paths + /tmp /cache, RO system paths),
     installs seccomp, execs target. `/write` `/read` `/close` `/list`
     HTTP endpoints wired in `http.go`; skill path keeps the serialized
     direct-exec `Run` with fd credential passing.
   - `seccomp_linux.go` — hand-built cBPF denylist, x86_64 audit check,
     ptrace/process_vm/mount family/modules/bpf/io_uring/keyctl/setns/
     pidfd_getfd/unshare blocked, clone namespace flags filtered,
     clone3 answered ENOSYS.
   - `main.go` dispatches `shim` before the PID 1 check; bootstrap learns
     `install-hardening`.
3. **Backend** (`spawn-controller`): `InstallHardening` stages the policy
   over the exec channel after the token; `hardeningPolicy` renders RO/RW
   from workspace mounts; `/tmp` and `/cache` are executable 256 MiB
   tmpfs ceilings; `worker_launch` installs hardening before probe.
4. **Image** (`deploy/terminal-worker.Dockerfile`): debian bookworm-slim,
   bash coreutils git ripgrep jq python3+uv, node 22 copied from the
   node image, Go from the golang image, cargo+rustup with a prefetched
   offline crate cache (serde serde_json clap anyhow thiserror).
   **Digests are currently unpinned tags — pin them after first build.**
5. Docs: `docs/phases/14b-brief.md`, `adr/2026-11-27-terminal-hardening.md`.

Build+lint state at commit: `go build ./...` green, golangci-lint green
on the whole repo.

## Not yet done (in priority order)

1. **Verify image build** — `docker build -f deploy/terminal-worker.Dockerfile`
   was running when this was written; then pin the base digests.
2. **Compile-check worker_launch lint** — last lint run was in flight;
   the gofmt issue was fixed, confirm 0 issues.
3. **tool-hub integration** (`services/tool-hub`):
   - `terminal_exec` schema: add `command`/`pty`/`yield_ms`/`session`;
   - new tools `terminal_write` `terminal_read` `terminal_close` +
     session list (or reuse), capability `terminal.exec` covers all;
   - durable `terminal_sessions` table: owner/space/session/cursor,
     close on digest change, lease renewal while sessions live;
   - output smart head+tail when truncated, spill pointer in result.
4. **Smoke test in a real worker** (manual first, then e2e):
   bash -c pipeline, PTY session with cd/export persistence, ctrl-c,
   ring cursor read, spill over 100 KiB, Landlock denial of /run/hhub
   and /etc/shadow writes, seccomp EPERM on unshare/ptrace, network
   unreachable.
5. **Scripts** (`script_save/list/run/remove`): workspace `scripts/<name>`
   + `script.yaml`, `.bin` shims in PATH (cellinit baseEnv already has
   `/workspace/scripts/.bin` first in PATH), go/rust compile cache by
   sha256, `node --experimental-strip-types` for ts, `uv run --offline`
   for python.
6. **Freeze+reclaim**: spawn-controller pause via Docker API after 2 min
   without in-flight execs; `/sys/fs/cgroup/docker` narrow bind mount
   for memory.reclaim; unpause on next terminal call. Admission control
   working-set + per-user 2 + control-plane memory-reservation in compose.
7. **e2e invariants** from the brief; then `just check`, merge, tag
   `v0.0.14.1`.

## Known design notes

- Skill scripts also execute through the shim only if they go through
  the terminal engine; the legacy `Run` path does NOT harden yet.
  Unify: route skill execution through spawnSession with fd passing.
- `stdout`/`stderr` in non-pty responses both map to merged ring output
  for now (Stdout set, Stderr empty). If split streams matter, pump
  stderr into its own bounded buffer.
- The idempotency `seen` map is unbounded-ish (4096 cap then capacity
  error) — fine for worker lifetimes.
- Frozen-worker wake must bypass the idempotency replay rejection.
