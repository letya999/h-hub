#!/bin/sh
set -eu
umask 077

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

case "$#" in
  0)
    storage=$(cd /src && go run ./tools/descriptor storage)
    workspace_pair=${storage#* }
    workspace=${workspace_pair%%:*}
    projection_pair=$(cd /src && go run ./tools/descriptor skill-projections)
    projection=${projection_pair%%:*}
    ;;
  2) workspace=$1; projection=$2 ;;
  *) fail 'usage: skill-projections-transfer.sh [workspace-volume projection-volume]' ;;
esac
for volume in "$workspace" "$projection"; do
  case "$volume" in ''|[!a-zA-Z0-9]*|*[!a-zA-Z0-9_.-]*) fail 'invalid projection transfer volume name' ;; esac
done
test "$workspace" != "$projection" || fail 'workspace and projection volumes must differ'

. /src/tools/backup/workspace.sh

check_stopped() {
  for volume in "$workspace" "$projection"; do
    live=$(docker ps -q --filter "volume=$volume")
    test -z "$live" || fail "stop all containers mounting $volume before skill projection transfer"
  done
}

check_stopped
docker volume inspect "$workspace" >/dev/null
docker volume create "$projection" >/dev/null
scratch=$(mktemp -d)
trap 'rm -f "$scratch/source" "$scratch/target" "$scratch/archive"; rmdir "$scratch"' EXIT

workspace_archive projection-manifest "$workspace" > "$scratch/source"
state=$(workspace_archive projection-target "$projection")
if test "$state" = empty; then
  workspace_archive projection-capture "$workspace" > "$scratch/archive"
  check_stopped
  workspace_archive projection-restore "$projection" < "$scratch/archive"
fi
test "$(workspace_archive projection-target "$projection")" = present || fail 'skill projection target is missing'
workspace_archive manifest "$projection" > "$scratch/target"
cmp -s "$scratch/source" "$scratch/target" || fail 'skill projection copies differ. Both volumes were preserved'
workspace_archive projection-manifest "$workspace" > "$scratch/target"
cmp -s "$scratch/source" "$scratch/target" || fail 'workspace skill projections changed during transfer'
check_stopped
workspace_archive projection-mark "$workspace"
printf '%s\n' 'Skill projection trees verified in the new volume. The source trees were preserved.'
