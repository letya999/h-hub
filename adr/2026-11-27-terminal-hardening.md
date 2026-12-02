# Isolate terminal workers and prioritize tool children for OOM

Constrain file and syscall access with Landlock and seccomp. Terminal workers have no network and supervise children. A greedy child is killed before its supervisor and sibling sessions. Session state survives a worker freeze and a tool-hub restart.

Invariants

- `adr.terminal-hardening.landlock-confined`
- `adr.terminal-hardening.seccomp-confined`
- `adr.terminal-hardening.no-network`
- `adr.terminal-hardening.oom-priority`
- `adr.terminal-hardening.session-durable`
