#!/bin/bash
set -euo pipefail
data="$PWD/../h-hub-data"
mkdir -p "$data/backups"
recovery=$(mktemp -d)
trap 'rm -rf "$recovery"' EXIT
docker run --rm -v "$PWD:/src:ro" -v "$recovery:/run/hhub-recovery" hhub-dev:local \
    go run ./tools/recovery keygen /run/hhub-recovery
docker run --rm -v hhub-conf:/etc/hhub:ro --entrypoint cat hhub-hubctl:local /etc/hhub/keys/operator.pub > "$recovery/operator.pub"
docker run --init --rm --network hhub --tmpfs /recovery:rw,noexec,nosuid,nodev,size=1g -v /var/run/docker.sock:/var/run/docker.sock \
    -v "$PWD:/src:ro" -v "$data/backups:/backup" -v "$data/secrets:/run/hhub-secrets:ro" \
    -v "$recovery/recipient:/run/hhub-recovery/recipient:ro" \
    -v hhub-conf:/etc/hhub:ro hhub-dev:local sh tools/backup/backup.sh with-session
docker run --init --rm --network none --tmpfs /recovery:rw,noexec,nosuid,nodev,size=1g -v /var/run/docker.sock:/var/run/docker.sock \
    -v "$PWD:/src:ro" -v "$data/backups:/backup:ro" -v "$recovery:/run/hhub-recovery:ro" \
    hhub-dev:local sh tools/backup/restore-drill.sh
