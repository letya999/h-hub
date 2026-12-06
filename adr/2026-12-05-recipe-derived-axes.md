# Store each recipe axis once and derive its dependents
Accepted (owner decision D3, 2026-12-05). Tool-hub consumes one egress catalog record and converts it into a reviewed recipe. A stored recipe declares the access application once. Executor, recipient, scope, authentication and delivery follow from the application and transport. Recipe and credential form share the field contract.
An OCI example stores `"application":{"headers":{"Authorization":"token"},"environment":{"API_TOKEN":"token"}}` inside `requirements[].access`. The reviewed worker receives only the declared environment name. The granting digest also covers the field mapping.
Recipes with the earlier duplicate shape require fresh review under the [store ADR](2026-11-22-store.md).
| Secret visibility | Before | After |
| --- | --- | --- |
| Account plaintext | Broker, scoped egress and approved child | Same |

| Network reachability | Before | After |
| --- | --- | --- |
| Connector worker | Leased, reviewed CONNECT authorities | Same |
