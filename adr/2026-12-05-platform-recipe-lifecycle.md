# Review a recipe once for the whole installation

Status: accepted (owner decision B4). Extends the [catalog](2026-11-30-connector-catalog.md) and the [recipe target](2026-12-03-connector-recipe-contract.md). Evidence follows `adr.platform-recipe-lifecycle.reviewed-once` in the [proof register](../docs/proof.md).

A recipe is platform property, not a user's. It moves through `draft`, `published`, and then `superseded` or `retired`, and the row records who reviewed it, when, and the revision it replaces. Only a principal holding `connectors.review` publishes one. A published recipe installs in any space without a second recipe review: the owner approves their own connection, which names its target and the rights that connection projects, and enters their own credentials. One review therefore serves every later user, and no secret is shared with them, because a credential belongs to the connection and never to the recipe.

A changed source produces a new draft instead of editing the published revision. The draft carries a difference against the published one over hosts, environment, launch, tool inventory and verification, and the review card shows those differences first, so a review reads what changed rather than the whole recipe again. Connections keep running on the published revision until the new one is published. A retired recipe admits no new connection.

Invariant `adr.platform-recipe-lifecycle.reviewed-once`. See the [proof register](../docs/proof.md).
