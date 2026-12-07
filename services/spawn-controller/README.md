# spawn-controller

Manage the Docker lifecycle of spaces and workers. See [ownership](../../docs/ownership.md#spawn-controller).

Connector workers with a proxy lease join the project's dedicated connector network. Workers without a lease start with networking disabled.
