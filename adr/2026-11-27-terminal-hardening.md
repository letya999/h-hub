# Terminal hardening, interactive sessions and the idle economy

Status: accepted (owner decision, 2026-11-27).

## Context

Phase 14 shipped one-shot argv execution: no shell semantics, no PTY,
no state between commands, output truncated at 32 KiB and lost, a
noexec `/tmp` breaking compilers, and no saved-script system. Research
across OpenSandbox, OpenShell, sbsh/gbash, sandboxing literature
(arXiv 2605.27042 shows command allowlists are bypassed in seconds)
and measurements on the host established the constraints.

## Decision

Cellinit executes through a pre-exec shim (`/proc/self/exe shim`) that
self-applies, fail-closed: Landlock (verified ABI 3 on the target
host: workspace layout plus fixed system paths, `/run/hhub` denied to
children), a hand-built seccomp BPF denylist in pure Go (ptrace,
process_vm, namespace-creating clone/unshare flags, clone3 answered
ENOSYS so libc falls back to filtered clone, the mount family, module
loading, bpf, io_uring, keyctl, setns, pidfd_getfd), OOM score
adjustment +900 so the kernel kills children before cellinit, and a
descriptor scrub. Command allowlists are rejected as a control.

Sessions are first-class in cellinit: bare bash on a real PTY keeps
cwd and exports; one-shot commands use `bash -c` or direct argv.
`yield_ms` returns either the finished result or a session id with a
ring-buffer cursor. Output lives in a 1 MiB ring with a monotonic
cursor plus a bounded spill file under `/tmp`, read back through the
read endpoint. VT100 screen emulation is rejected (owner decision).

One debian image carries all four language toolchains; image layers
are shared across workers so the cost is per host, not per user.
`memory.max` 1 GiB is a ceiling, not a reservation: measured peaks are
72 MiB for rustc single-file, 285 MiB for go build, 6 MiB python, 44
MiB node. cgroupfs delegation inside containers is impossible
(verified read-only), so per-exec nested cgroups are replaced by the
OOM score hierarchy plus the container ceiling; rlimits are rejected
because virtual-memory accounting breaks Go and Node runtimes.

Idle workers are frozen with engine pause and proactively reclaimed
through a narrow cgroupfs bind mount (`/sys/fs/cgroup/docker` only);
measured 3.4 MiB to 368 KiB resident, wake in ~0.5 s with session
state intact. Admission uses measured fleet memory with a 25 percent
reserve (PandaStack working-set mode) instead of summing ceilings.
Per-user ceiling stays 2, total 8 in the descriptor. Control-plane
services carry `memory-reservation` (kernel `memory.low`).

## Rejected

- Embedding OpenShell (second control plane, OPA instead of grants,
  per-sandbox supervisor) or OpenSandbox execd (fail-open hardening,
  Gin/Jupyter dependencies).
- WASM shells (sbsh, gbash, bashkit) as the terminal: they cannot run
  real go/rustc/node binaries or PTYs. WASM runners remain a phase 20
  optimization for high-frequency script execution.
- gVisor as default: +20 MiB fixed and ~60 percent interpreter memory
  per worker for marginal gain over the stacked Linux boundary. It
  stays a descriptor option for paranoid deployments.
- Command allowlists, VT100 emulation, separate per-language images.

## Critical invariants

- `adr.terminal-hardening.landlock-confined`: writes outside the
  workspace and reads of `/run/hhub` fail with EACCES from inside real
  bash and a compiled Go binary (proof: e2e).
- `adr.terminal-hardening.seccomp-confined`: ptrace, unshare and mount
  fail with EPERM inside the worker (proof: e2e).
- `adr.terminal-hardening.no-network`: TCP, UDP and DNS to any host
  fail with ENETUNREACH (proof: e2e).
- `adr.terminal-hardening.oom-priority`: a greedy child dies while
  cellinit and a sibling session survive (proof: e2e).
- `adr.terminal-hardening.session-durable`: session state survives
  freeze and a tool-hub restart (proof: e2e).
