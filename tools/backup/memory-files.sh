memory_archive() (
  mode=$1
  volume=$2
  case "$volume" in
    ''|[!a-zA-Z0-9]*|*[!a-zA-Z0-9_.-]*) echo 'invalid memory volume name' >&2; exit 1 ;;
  esac
  docker volume inspect "$volume" >/dev/null
  mount="type=volume,source=$volume,target=/memory-storage"
  if test "$mode" = capture; then mount="$mount,readonly"; fi
  docker run --rm -i --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges --user 0:0 --mount "$mount" \
    --entrypoint /opt/hermes/.venv/bin/python "$(cat /src/deploy/hermes-image.ref)" \
    -c "$(cat /src/tools/backup/memory-archive.py)" "$mode"
)

capture_memory_files() (
  dest=$1
  volume=$2
  postgres=${3:-postgres}
  # Capture the database before archiving the immutable objects it references.
  docker exec "$postgres" pg_dump -U postgres -Fc memory_hub > "$dest/db/memory_hub.dump"
  manifest="$dest/.memory-records"
  docker exec "$postgres" psql -X -U postgres -d memory_hub -Atq -v ON_ERROR_STOP=1 \
    -c "SELECT id FROM (SELECT DISTINCT ON (owner,space,entry) id,kind,vault_commit FROM memory_revisions ORDER BY owner,space,entry,sequence DESC) current WHERE kind<>'forget' AND vault_commit='' ORDER BY id" > "$manifest"
  memory_archive capture "$volume" < "$manifest" > "$dest/memory-vault.tar.gz"
  rm "$manifest"
)
