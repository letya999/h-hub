# Use one evidenced recipe per connector revision

Status: accepted (owner decision, 2026-12-03). Target design. Evidence in the [proof register](../docs/proof.md).

Extends the [catalog](2026-11-30-connector-catalog.md), [published sources](2026-12-01-connector-recipe-source.md) and [package builds](2026-12-01-package-hosts.md). Tool-hub owns and approves one secret-free recipe digest for a launch plan, tool inventory, and named access requirements. Launch declares packaging (OCI, MCPB, package, Git, or remote endpoint) separately from transport (stdio, Streamable HTTP, legacy SSE, or a registered adapter). A custom transport names its protocol and supported adapter. Spawn-controller owns Docker and builds local artifacts from reviewed source, dependency and base pins, without runtime credentials. Egress-gateway owns network access. Calls follow the [descriptor edges](2026-11-23-service-edges.md).

Code extracts bounded, typed facts from OCI metadata and known manifests, MCPB, registry records and structured files at a pinned Git commit. Facts carry provenance. The model receives only the normalized facts and permitted choices through model-gateway and returns a structured draft referencing those facts. Tool-hub validates and pins the result. Access requirements declare receiver, scope, destination, auth alternatives and named text, JSON or byte fields with requiredness, sensitivity and limits. Required slots are cumulative. Choose a declared alternative when binding and fail closed if it fails. Zero slots means anonymous access. Raw source text, environment values and secret defaults stay outside model input. Missing or conflicting facts require a reviewed declaration for that digest before opening a form.

Structured catalog writes use a deterministic JSON digest. Decode an old approved payload into the structured representation. Preserve its stored digest on an equivalent re-import, including a seeding replay, and reject changes to an approved version.

Invariant `adr.connector-recipe-contract.evidenced-recipe`. See the [proof register](../docs/proof.md).
