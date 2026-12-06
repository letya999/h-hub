# Bound connector proxy tunnels

Accepted (2026-12-06). One private peer list keeps distinct SSH and CONNECT authorities and resolves each admitted name to private addresses only. The proxy caps concurrent tunnels at 32 and relays up to 16 MiB per direction before lease expiry. The Git test worker trusts its ephemeral fixture certificate for its configured peer.

| Secret visibility | Before | After |
| --- | --- | --- |
| Broker, cellinit and egress | Scoped account plaintext and proxy leases | Same |

| Network reachability | Before | After |
| --- | --- | --- |
| Leased worker | Reviewed host and port via CONNECT | Same authority with byte, lifetime and concurrency limits |
