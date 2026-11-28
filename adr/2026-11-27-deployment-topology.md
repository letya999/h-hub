# Derive service wiring from the deployment descriptor

Records the network model and the 14c items 6, 7 and 11 target. Owner review pending.

## Context

Operators currently have to align the normal Compose stack, CLI and restore drill by hand. An address that resolves on a Docker bridge does not identify a trusted caller.

## Decision

The descriptor declares service role/zone, enabled services, mounts, workers, limits and directed operations. Derive deployment-specific endpoints and mount paths from that inventory in one render. Read the short declared `HHUB_*` environment (at most ten per service) once into config. Pass worker policy explicitly to its consumers. Keep wire contracts independent of packaged descriptor paths. `keydist` renders the explicit worker-policy file consumed by spawn-controller and tool-hub; restore uses the same deployment wiring.

`control`, `agent`, `space`, `secret`, `edge` and `egress` describe responsibilities. Compose joins deployed services to `hhub`, joins both peers of space edges as needed to `hhub-space`, and gives edge/egress services `hhub-egress`. Runtimes join the space bridge. Terminal workers use `NetworkMode=none` and a scoped Unix socket. Space runtimes have no direct database route. Docker network membership is bidirectional and shared. Each receiving operation must still validate token purpose, audience and a declared caller edge.

Exercise reachability and authorization in separate matrices. Record, for each caller, which endpoints it can open and which operations accept its identity. Check config loading, generated Compose, restore and install against the same declarations. Verify the distinction for privileged install/backup/test tooling with Docker access as well as running services.

## Rejected

One bridge per zone is insufficient to prove a directed operation policy. Hand-writing endpoints and render mounts in every launcher creates a second deployment specification.

## Invariants

Acceptance is deferred to phase 14c. See the [proof register](../docs/invariants.md).

- `adr.deployment-topology.wiring-agrees` — A changed deployment endpoint or mount must reach service startup and restore together. An undeclared operation must remain denied even on a reachable peer.

[Descriptor](../deploy/descriptor.yaml), [network derivation](../internal/descriptor/compose.go), [worker policy distribution](../cmd/keydist/main.go), [restore wiring](../tools/backup/restore-drill.sh), [edge verification](2026-11-23-service-edges.md).
