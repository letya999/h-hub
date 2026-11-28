#!/bin/sh
set -eu
set -f
umask 077

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

mode=${1:-}
case "$mode" in forward|rollback) ;; *) fail 'usage: workspace-transfer.sh forward|rollback [render-volume workspace-volume]' ;; esac
if test "$#" -eq 1; then
  storage=$(cd /src && go run ./tools/descriptor storage)
  set -- $storage
  test "$#" -eq 2 || fail 'invalid descriptor storage mounts'
  render=${1%%:*}
  workspace=${2%%:*}
elif test "$#" -eq 3; then
  render=$2
  workspace=$3
else
  fail 'pass both volume names or use the descriptor'
fi
for volume in "$render" "$workspace"; do
  case "$volume" in ''|.*|*[!a-zA-Z0-9_.-]*) fail 'invalid storage volume name' ;; esac
done
test "$render" != "$workspace" || fail 'render and workspace volumes must differ'

. /src/tools/backup/workspace.sh
dev="hhub-dev@$(cat /src/deploy/dev-image.ref)"

check_stopped() {
  for volume in "$render" "$workspace"; do
    live=$(docker ps -q --filter "volume=$volume")
    test -z "$live" || fail "stop all containers mounting $volume before workspace transfer"
  done
  old=$(docker ps -aq --filter "volume=$render" --filter 'label=hhub.managed=true')
  test -z "$old" || fail 'drain and remove runtimes and workers with old workspace mounts'
}

workspace_volume() {
  access=$1
  command=$2
  docker run --rm --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges -v "$workspace:/data:$access" \
    --entrypoint /bin/sh "$dev" -eu -c "$command"
}

check_stopped
docker volume inspect "$render" >/dev/null
if test "$mode" = forward; then
  docker volume create "$workspace" >/dev/null
else
  docker volume inspect "$workspace" >/dev/null
fi
scratch=$(mktemp -d)
trap 'rm -f "$scratch/source" "$scratch/target" "$scratch/archive"; rmdir "$scratch"' EXIT

workspace_archive manifest "$render" > "$scratch/source"
present=$(workspace_volume ro '
  if test -L /data/workspaces; then exit 1; fi
  if test -d /data/workspaces; then printf yes
  elif test -e /data/workspaces; then exit 1
  else printf no
  fi
')
if test "$mode" = forward && test "$present" = no; then
  workspace_archive capture "$render" > "$scratch/archive"
  check_stopped
  workspace_archive restore "$workspace" < "$scratch/archive"
fi
workspace_archive manifest "$workspace" > "$scratch/target"
check_stopped
cmp -s "$scratch/source" "$scratch/target" || fail 'workspace copies differ. Both volumes were preserved'
workspace_archive manifest "$render" > "$scratch/target"
cmp -s "$scratch/source" "$scratch/target" || fail 'render workspace changed during transfer'
check_stopped

if test "$mode" = forward; then
  workspace_volume rw '
    test -d /data/workspaces
    umask 077
    marker=/data/.hhub-workspace-migrated
    test ! -L "$marker"
    if test -e "$marker"; then
      test -f "$marker"
    else
      set -C
      : > "$marker"
    fi
  '
  printf '%s\n' 'Workspace verified in the new volume. The source remains available for rollback.'
else
  workspace_volume rw '
    rm -f /data/.hhub-workspace-migrated
    if test -d /data/workspaces; then
      saved=$(mktemp -d /data/.workspace-rollback.XXXXXX)
      mv /data/workspaces "$saved/"
    fi
  '
  printf '%s\n' 'Workspace rollback verified. The previous installation can use the original render volume.'
fi
