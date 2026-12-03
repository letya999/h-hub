# Defer binding multiple credential requirements

Status: accepted (owner decision, 2026-12-03).

Keep the [connector recipe](2026-12-03-connector-recipe-contract.md) and [account](2026-12-03-connector-credential-accounts.md) boundaries. Phase 18 admits anonymous connections and the supported single reviewed credential plan. An instance can bind an existing compatible account. The broker selects a specific version and checks its scoped reference before issuing a lease.

Defer binding several required slots atomically, selecting between authentication alternatives per slot, and retiring the compatibility limit of eight field names. Each slot will need an explicit owner decision, exact consumer and independent revocation scope. Do not select a different alternative after a failed lease or widen an existing binding during migration. Reopen with a connector that needs two simultaneous credentials. Acceptance must show that both work and that a partial bind or missing required slot cannot authorize an incomplete connection.
