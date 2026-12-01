workspace_archive() (
  mode=$1
  volume=$2
  case "$volume" in
    ''|[!a-zA-Z0-9]*|*[!a-zA-Z0-9_.-]*) echo 'invalid workspace volume name' >&2; exit 1 ;;
  esac
  docker volume inspect "$volume" >/dev/null
  mount="type=volume,source=$volume,target=/workspace-storage"
  case "$mode" in
    capture|manifest|user-capture|projection-capture|projection-manifest|projection-target|revision-capture) mount="$mount,readonly" ;;
    restore|user-restore|projection-restore|projection-mark|revision-restore) ;;
    *) echo 'invalid workspace archive operation' >&2; exit 1 ;;
  esac
  docker run --rm -i --network none --read-only --cap-drop ALL \
    --cap-add DAC_OVERRIDE --cap-add CHOWN --cap-add FOWNER \
    --security-opt no-new-privileges --user 0:0 --mount "$mount" \
    --entrypoint /opt/hermes/.venv/bin/python "$(cat /src/deploy/hermes-image.ref)" \
    -c "$(cat /src/tools/backup/workspace-archive.py)" "$mode"
)

workspace_probe_container() (
  valid_session_space "$2"
  containers=$(docker ps -q --filter "network=$1" --filter "label=hhub.space=$2" \
    --filter label=hhub.managed=true)
  set -- $containers
  if test "$#" -ne 1; then
    echo 'expected one live runtime for workspace probe' >&2
    exit 1
  fi
  printf '%s\n' "$1"
)

workspace_probe_file=/workspace/files/.hhub-backup-probe
