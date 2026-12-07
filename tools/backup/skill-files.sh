# Keep referenced trees live until the tool-hub DB dump and tree archive are complete.
capture_skill_files() (
  dest=$1
  volume=$2
  requests="$dest/.skill-snapshot-requests"
  replies="$dest/.skill-snapshot-replies"
  mkfifo "$requests"
  exec 3<>"$requests"
  docker exec -i "${source_pg:-postgres}" psql -X -U postgres -d tool_hub -Atq -v ON_ERROR_STOP=1 <&3 >"$replies" &
  waiter=$!
  unlock() {
    printf '%s\n' '\q' >&3
    wait "$waiter"
  }
  trap 'unlock || true' EXIT
  printf '%s\n' 'BEGIN;' "SET LOCAL lock_timeout = '30s';" \
    'LOCK TABLE skill_revisions IN SHARE MODE;' '\echo skill-files-locked' >&3
  for attempt in $(seq 1 30); do
    if grep -qx skill-files-locked "$replies"; then break; fi
    if ! kill -0 "$waiter" 2>/dev/null; then break; fi
    sleep 1
  done
  if ! grep -qx skill-files-locked "$replies"; then
    echo 'could not lock the database snapshot of skill files' >&2
    exit 1
  fi
  docker exec "${source_pg:-postgres}" pg_dump -U postgres -Fc tool_hub > "$dest/db/tool_hub.dump"
  workspace_archive revision-capture "$volume" > "$dest/skill-revisions.tar.gz"
  unlock
  trap - EXIT
  rm "$requests" "$replies"
)
