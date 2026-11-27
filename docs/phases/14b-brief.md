# Phase 14b · Interactive terminal, hardening and scripts

Release `v0.0.14.1` follows the Phase 14 merge. It widens the worker
terminal from one-shot argv execution into a real interactive shell,
and hardens the execution boundary with kernel-enforced confinement.
Owner decisions of 2026-11-27: no VT100 screen emulation; one universal
image with four language toolchains; freeze+reclaim for idle workers;
WASM runners stay in their assigned phase.

## Execution modes and sessions

Cellinit accepts a shell command string (`command` through
`/bin/bash -c`) or a direct argument vector (`argv`). Exactly one is
required. Every process starts through a hardening shim in its own
process group. An exec call carries `yield_ms`: a command finishing
inside the window returns its result at once; a still-running command
returns a session id, a merged output snapshot and a byte cursor.

Sessions are first-class inside cellinit: interactive shells on a real
PTY (bare bash, keeping cwd and exported variables), long-running
commands, and REPLs. `write` feeds stdin or control keys, `read`
returns output from a cursor, `close` signals or kills the process
group, `list` enumerates live and recently finished sessions. Output
lives in a 1 MiB ring buffer with a monotonic cursor and a dropped
counter; overflow spills to a bounded file under tmpfs, readable
through `read` with an offset.

## Kernel-enforced confinement

A pre-exec shim self-applies, fail-closed: a Landlock ruleset built
from the passport workspace layout plus fixed system paths, a seccomp
BPF denylist (ptrace, process_vm, unshare and clone namespace flags,
clone3 reported as missing so libc falls back to filtered clone, the
mount family, module loading, bpf, io_uring, keyctl), an OOM score
adjustment making children the first kernel victims, and a descriptor
scrub. Generation tokens and credential envelopes under `/run/hhub`
are unreachable to children. Docker defaults (cap-drop ALL, read-only
rootfs, non-root, no-new-privileges, network none) stay as the outer
layer; command allowlists are rejected as a control because they are
trivially bypassed.

## Image, resources and environment

One `debian:bookworm-slim` image carries bash, coreutils, git, ripgrep,
jq, python3 with uv, Node.js 22, Go and Rust pinned toolchains, and an
offline crate cache. `/tmp` is executable tmpfs; `/run/hhub` stays
noexec; `/cache` is a per-space volume for compiler caches. The
terminal profile ceiling is 1 GiB memory, 2 CPUs, 256 PIDs, narrowed
by passports. Environment comes in three levels: cellinit base
variables, optional non-secret `terminal.env` passport entries scanned
for secret shapes, and per-call variables with a narrowed reserved
list. Credential delivery keeps the phase 13 out-of-band channel.

## Saved scripts

A space keeps scripts under `workspace scripts/<name>/` with a
`script.yaml` manifest (language go, ts, python or rust, entry point,
description). `script_save` scans for secret shapes, compiles or
syntax-checks inside the worker and installs a shim in `scripts/.bin`,
which leads the worker PATH, so saved scripts compose in bash
pipelines. Go and Rust compile to cached binaries keyed by source
hash. `script_list` and `script_remove` complete the toolset.

## Idle economy and admission

A worker without in-flight executions for two minutes is frozen
through the engine pause and its anonymous memory is reclaimed to
swap through a narrow cgroupfs mount; the next terminal call wakes it
in under a second with session state intact. Workers still scale to
zero on the lease TTL. Spawn-controller admits claims against measured
fleet memory with a reserve instead of the sum of ceilings, returning
a retryable capacity refusal over budget. Control-plane services carry
memory reservations so a worker storm cannot starve them.

## Readiness

- Prove the negative boundary invariants on real containers:
  `adr.terminal-hardening.landlock-confined`, `adr.terminal-hardening.seccomp-confined`,
  `adr.terminal-hardening.no-network`, `adr.terminal-hardening.oom-priority`.
- Prove `adr.terminal-hardening.session-durable` (state survives freeze and a
  tool-hub restart), `sys.terminal-output-spill`,
  `sys.terminal-grant-revoke-kills-session`,
  `sys.terminal-scripts-4langs` and the four-language pipeline.
- All v0.0.14 worker invariants stay green; `just check` passes.
- Merge through green CI, tag `v0.0.14.1`, record the proof matrix
  and timings in the phase report.
