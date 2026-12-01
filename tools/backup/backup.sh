#!/bin/sh
set -eu
if [ "${HHUB_PROJECT:-hhub}" != hhub ]; then
  echo "backup requires the default hhub installation" >&2
  exit 2
fi
umask 077

stamp=$(date -u +%Y%m%dT%H%M%SZ)
dest="/backup/.$stamp"
mkdir "$dest"
mkdir "$dest/db" "$dest/conf" "$dest/sessions"
. /src/tools/backup/sessions.sh
. /src/tools/backup/workspace.sh
. /src/tools/backup/skill-probe.sh
. /src/tools/backup/skill-files.sh
. /src/tools/backup/memory-files.sh
storage=$(go run ./tools/descriptor storage)
workspace_pair=${storage#* }
workspace_volume=${workspace_pair%%:*}
projection_pair=$(go run ./tools/descriptor skill-projections)
projection_volume=${projection_pair%%:*}
memory_pair=$(go run ./tools/descriptor memory-vault)
memory_volume=${memory_pair%%:*}

source_hubctl() {
  docker run --rm -i --network hhub -v hhub-conf:/etc/hhub:ro hhub-hubctl:local "$@"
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
  runtime=$(workspace_probe_container hhub-space "$2")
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
docker exec postgres pg_dumpall -U postgres --globals-only > "$dest/globals.sql"
docker exec postgres psql -U postgres -Atq -c \
  'SELECT datname FROM pg_database WHERE datistemplate = false ORDER BY datname' > "$dest/databases"

while IFS= read -r db; do
  case "$db" in
    ''|*[!a-zA-Z0-9_]* ) echo "invalid database name: $db" >&2; exit 1 ;;
  esac
  if test "$db" != tool_hub && test "$db" != memory_hub; then
    docker exec postgres pg_dump -U postgres -Fc "$db" > "$dest/db/$db.dump"
  fi
done < "$dest/databases"

source_hubctl secret snapshot
docker cp credential-broker:/data/broker-snapshot.db "$dest/broker-snapshot.db"
source_hubctl secret list > "$dest/broker-connections.txt"

network=hhub-space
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
capture_skill_files "$dest" "$projection_volume"
capture_memory_files "$dest" "$memory_volume"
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
    session-volumes session-probe workspace-format workspace.tar.gz skill-revisions.tar.gz skill-probe memory-vault.tar.gz
  while IFS= read -r space; do sha256sum "sessions/$space.tar.gz"; done < session-volumes
) > "$dest/SHA256SUMS"
published="/backup/$stamp"
test ! -e "$published"
mv "$dest" "$published"
printf 'backup: %s (%s databases, %s session volumes)\n' \
  "$published" "$(wc -l < "$published/databases")" "$(wc -l < "$published/session-volumes")"
