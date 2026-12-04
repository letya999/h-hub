# Use one evidenced recipe per connector revision
Status: accepted (owner decision, 2026-12-03). Target design. Evidence in the [proof register](../docs/proof.md).

Extends the [catalog](2026-11-30-connector-catalog.md), [published sources](2026-12-01-connector-recipe-source.md) and [package builds](2026-12-01-package-hosts.md). Tool-hub approves one secret-free digest for launch, inventory and access. Packaging and transport are independent. Each registered transport declares compatible packages and its executor. Legacy SSE pins the stream URL, same-origin POST path and session parameter. Published SSE uses the stream path and `sessionid`. An operator import can pin a different path or parameter. Spawn-controller builds offline without runtime credentials. Egress-gateway owns network access under [descriptor edges](2026-11-23-service-edges.md).

Code extracts bounded, typed facts from OCI metadata and known manifests, MCPB, registry records and structured files at a pinned Git commit. Facts carry provenance. Tool-hub validates and pins the recipe from these facts and reviewed declarations without an extra model call. Access requirements declare receiver, scope, destination, auth alternatives and named text, JSON or byte fields with requiredness, sensitivity and limits. Required slots are cumulative. Choose a declared alternative when binding and fail closed if it fails. Zero slots means anonymous access. Raw source text, environment values and secret defaults stay outside model input. Missing or conflicting facts require a reviewed declaration for that digest before opening a form.

Structured catalog writes use a deterministic JSON digest. Preserve an approved digest on an equivalent re-import, including a seeding replay. The [typed access contract](2026-12-04-typed-connector-access.md) requires fresh review for earlier flat credential declarations.

Invariant `adr.connector-recipe-contract.evidenced-recipe`. See the [proof register](../docs/proof.md).
