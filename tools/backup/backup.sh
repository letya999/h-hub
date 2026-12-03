#!/bin/sh
set -euo pipefail
umask 077
. /src/tools/backup/keyring.sh
test -s /run/hhub-recovery/recipient

stamp=$(date -u +%Y%m%dT%H%M%SZ)
scratch=$(recovery_tmpfs)
dest="$scratch/data"
pending=
paused=
resume_writers() {
  failed=
  for service in $paused; do
    if ! docker unpause "$service" >/dev/null; then failed="$service $failed"; fi
  done
  paused=$failed
  test -z "$failed"
}
cleanup_backup() {
  resume_writers || echo 'backup could not resume all source services' >&2
  if test -n "$pending"; then rm -rf "$pending"; fi
  rm -rf "$scratch"
}
trap cleanup_backup EXIT
mkdir "$dest"
mkdir "$dest/db" "$dest/conf" "$dest/sessions"
. /src/tools/backup/sessions.sh
. /src/tools/backup/workspace.sh
. /src/tools/backup/skill-probe.sh
. /src/tools/backup/skill-files.sh
. /src/tools/backup/memory-files.sh
storage=$(go run ./tools/descriptor storage)
workspace_pair=${storage#* }
workspace_volume=$(source_volume "${workspace_pair%%:*}")
projection_pair=$(go run ./tools/descriptor skill-projections)
projection_volume=$(source_volume "${projection_pair%%:*}")
memory_pair=$(go run ./tools/descriptor memory-vault)
memory_volume=$(source_volume "${memory_pair%%:*}")

source_hubctl() {
  docker run --rm -i --network "$project" -v "$project-conf:/etc/hhub:ro" hhub-hubctl:local "$@"
}

seed_session_probe() {
  probe="backup-probe-$stamp"
  registration=$(source_hubctl user add "$probe")
  set -- $registration
  if test "$#" -ne 3 || test "$1" != "$probe" || ! valid_session_space "$2"; then
    echo 'invalid backup probe registration' >&2
    exit 1
  fi
  answer=$(source_hubctl chat "$probe" "/start $3")
  case "$answer" in *"Account linked"*) ;; *) echo 'backup probe could not link' >&2; exit 1 ;; esac
  for marker in "one-$probe" "two-$probe"; do
    answer=$(source_hubctl chat "$probe" "remember marker $marker")
    case "$answer" in *"answer: remember marker $marker"*) ;; *) echo 'backup probe turn failed' >&2; exit 1 ;; esac
  done
  runtime=$(workspace_probe_container "$project-space" "$2")
  docker exec "$runtime" sh -ec 'test ! -e "$1"; test ! -L "$1"; printf "%s" "$2" > "$1"' \
    sh "$workspace_probe_file" "$probe"
  seed_skill_probe "$probe" "$2" > "$dest/skill-probe"
  source_hubctl user runtime-drain "$probe" "$2" >/dev/null
  printf '%s %s\n' "$probe" "$2" > "$dest/session-probe"
}

: > "$dest/session-probe"
: > "$dest/skill-probe"
case "${1:-plain}" in
  plain) ;;
  with-session) seed_session_probe ;;
  *) echo 'backup mode must be plain or with-session' >&2; exit 1 ;;
esac
cp /run/hhub-secrets/seal-kek "$dest/seal-kek"
cp /run/hhub-secrets/credential_broker-db-key "$dest/broker-db-key"
cp -a /etc/hhub/. "$dest/conf/"
docker exec "$source_pg" pg_dumpall -U postgres --globals-only > "$dest/globals.sql"
docker exec "$source_pg" psql -U postgres -Atq -c \
  'SELECT datname FROM pg_database WHERE datistemplate = false ORDER BY datname' > "$dest/databases"

while IFS= read -r db; do
  case "$db" in
    ''|*[!a-zA-Z0-9_]* ) echo "invalid database name: $db" >&2; exit 1 ;;
  esac
  if test "$db" != tool_hub && test "$db" != memory_hub && test "$db" != spawn_controller; then
    docker exec "$source_pg" pg_dump -U postgres -Fc "$db" > "$dest/db/$db.dump"
  fi
done < "$dest/databases"

record_images > "$dest/images"
# Keep new connector, intake and grant writes out of the shared restore point.
for service in ingress-gateway channel-hub egress-gateway tool-hub spawn-controller; do
  name=$(source_name "$service")
  docker pause "$name" >/dev/null
  paused="$name $paused"
done
date -u +%s > "$dest/restore-point"
capture_skill_files "$dest" "$projection_volume"
docker exec "$source_pg" pg_dump -U postgres -Fc spawn_controller > "$dest/db/spawn_controller.dump"
catalog_pins "$source_pg" > "$dest/catalog.json"
source_hubctl secret snapshot
docker cp "$source_broker:/data/broker-snapshot.db" "$dest/broker-snapshot.db"
source_hubctl secret list > "$dest/broker-connections.txt"
resume_writers

network="$project-space"
volumes=$(docker volume ls --format '{{.Name}}')
for volume in $volumes; do
  case "$volume" in "$network"-session-*-main) ;; *) continue ;; esac
  space=${volume#"$network"-session-}
  space=${space%-main}
  valid_session_space "$space"
  session_archive capture "$volume" > "$dest/sessions/$space.tar.gz"
  printf '%s\n' "$space"
done > "$dest/session-volumes"
workspace_archive user-capture "$workspace_volume" > "$dest/workspace.tar.gz"
capture_memory_files "$dest" "$memory_volume" "$source_pg"
printf '3\n' > "$dest/workspace-format"
if test -s "$dest/session-probe"; then
  read -r probe space < "$dest/session-probe"
  if ! grep -Fxq "$space" "$dest/session-volumes"; then
    echo "backup probe has no archived session volume: $space" >&2
    exit 1
  fi
fi
(
  cd "$dest"
  sha256sum db/*.dump databases seal-kek broker-db-key globals.sql broker-snapshot.db broker-connections.txt \
    session-volumes session-probe workspace-format workspace.tar.gz skill-revisions.tar.gz skill-probe memory-vault.tar.gz \
    images restore-point catalog.json
  while IFS= read -r space; do sha256sum "sessions/$space.tar.gz"; done < session-volumes
) > "$dest/SHA256SUMS"
published="/backup/$stamp"
test ! -e "$published"
pending=$(mktemp -d "/backup/.$stamp.XXXXXXXX")
recovery_tool seal "$dest" "$pending" /run/hhub-recovery/recipient /etc/hhub/keys/operator.key
mv "$pending" "$published"
pending=
printf 'backup: %s (%s databases, %s session volumes)\n' \
  "$published" "$(wc -l < "$dest/databases")" "$(wc -l < "$dest/session-volumes")"
