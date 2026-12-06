# Review a recipe once for the whole installation
Accepted (owner decision B4). Proof `adr.platform-recipe-lifecycle.reviewed-once`.
Tool-hub records who reviewed each platform recipe, when and which revision it replaces. A principal with `connectors.review` publishes it. Each owner approves their connection and uses their own credentials. A source change drafts a revision with visible differences in hosts, environment, launch, inventory and verification. Existing connections keep the approved revision. A retired recipe admits no new connection.
