# Seal connector account credentials to cellinit

Accepted (owner decision, 2026-12-06). Spawn-controller attests the live cellinit P-256 key, owner, space, connector scope, approved launch and call. Credential-broker checks the active binding and grant before sealing the value with HPKE and signing the envelope with its service key. Tool-hub forwards it on the authenticated worker socket. Cellinit checks issuer, call and expiry and unwraps the value for the reviewed child environment. Broker and egress retain their scoped plaintext paths. A slot-file lease exposes the value on the shared mount. Existing account bindings without an approved worker pin require review before delivery.

| Account secret visibility | Before | After |
| --- | --- | --- |
| Spawn-controller and tool-hub | No account plaintext lease | Public attestation and ciphertext only |
| Worker slot and execution | Slot-file delivery path and child environment | Cellinit memory and child environment |

| Network reachability | Before | After |
| --- | --- | --- |
| Worker and cellinit delivery | Leased CONNECT or no network, plus shared worker slot | Same network and an authenticated socket with a read-only tool-hub mount |
