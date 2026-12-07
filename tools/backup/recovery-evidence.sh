#!/bin/sh
set -euo pipefail
umask 077
. /src/tools/backup/keyring.sh
scratch=$(recovery_tmpfs)
pending=
remote="/tmp/hhub-recovery-pins-$(basename "$scratch").json"
cleanup_evidence() {
  docker exec "$source_broker" rm -f "$remote" >/dev/null 2>&1 || true
  if test -n "$pending"; then rm -f "$pending"; fi
  rm -rf "$scratch"
}
trap cleanup_evidence EXIT
bundle=$(select_backup "${1:-latest}")
catalog_pins "$source_pg" > "$scratch/catalog.json"
docker cp "$scratch/catalog.json" "$source_broker:$remote"
pending=$(mktemp /run/hhub-recovery/.evidence.XXXXXXXX)
docker exec "$source_broker" /svc recovery-export "$(backup_digest "$bundle")" "$remote" > "$pending"
mv "$pending" /run/hhub-recovery/evidence.json
pending=
echo 'signed keyring recovery evidence written'
