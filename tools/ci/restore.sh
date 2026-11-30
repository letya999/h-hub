#!/bin/bash
set -euo pipefail
data="$PWD/../h-hub-data"
mkdir -p "$data/backups"
docker run --init --rm --network hhub -v /var/run/docker.sock:/var/run/docker.sock \
    -v "$PWD:/src:ro" -v "$data/backups:/backup" -v "$data/secrets:/run/hhub-secrets:ro" \
    -v hhub-conf:/etc/hhub:ro hhub-dev:local sh tools/backup/backup.sh with-session
docker run --init --rm --network none -v /var/run/docker.sock:/var/run/docker.sock \
    -v "$PWD:/src:ro" -v "$data/backups:/backup:ro" hhub-dev:local sh tools/backup/restore-drill.sh
