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
  epoch=$(memory_snapshot_epoch "$postgres")
  case "$epoch" in *:0) ;; *) echo 'memory publication is in flight' >&2; exit 1 ;; esac
  # Capture the database before archiving the immutable objects it references.
  docker exec "$postgres" pg_dump -U postgres -Fc memory_hub > "$dest/db/memory_hub.dump"
  manifest="$dest/.memory-records"
  docker exec "$postgres" psql -X -U postgres -d memory_hub -Atq -v ON_ERROR_STOP=1 \
    -c "SELECT id FROM (SELECT DISTINCT ON (owner,space,entry) id,kind,vault_commit FROM memory_revisions ORDER BY owner,space,entry,sequence DESC) current WHERE kind<>'forget' AND vault_commit='' ORDER BY id" > "$manifest"
  memory_archive capture "$volume" < "$manifest" > "$dest/memory-vault.tar.gz"
  test "$epoch" = "$(memory_snapshot_epoch "$postgres")" || { echo 'memory changed during backup' >&2; exit 1; }
  rm "$manifest"
)

memory_snapshot_epoch() {
  docker exec "$1" psql -X -U postgres -d memory_hub -Atq -v ON_ERROR_STOP=1 -c \
    "SELECT COALESCE((SELECT max(sequence) FROM memory_revisions),0)::text || ':' || (SELECT count(*) FROM fsm.machines WHERE kind='memory_proposal' AND state='publishing')::text"
}

copy_memory_erasure_evidence() (
  source_postgres=$1
  target_postgres=$2
  database=$3
  row_file=$(mktemp)
  trap 'rm -f "$row_file"' EXIT
  docker exec "$source_postgres" psql -X -U postgres -d memory_hub -Atq -v ON_ERROR_STOP=1 \
    -c "SELECT replace(encode(convert_to(to_jsonb(e)::text,'UTF8'),'base64'),E'\n','') FROM memory_erasures e" \
    > "$row_file" || { echo 'cannot verify erasures against the source installation' >&2; exit 1; }
  {
    cat <<'SQL'
BEGIN;
CREATE TEMP TABLE erasure_proof (encoded text NOT NULL);
COPY erasure_proof FROM STDIN;
SQL
    cat "$row_file"
    printf '\\.\n'
    cat <<'SQL'
CREATE TABLE memory_restore_erasures AS
SELECT proof.* FROM erasure_proof p,
jsonb_to_record(convert_from(decode(p.encoded,'base64'),'UTF8')::jsonb)
AS proof(owner text, space text, run_hash text, line_hash text, operation text);
ALTER TABLE memory_restore_erasures OWNER TO memory_hub;
COMMIT;
SQL
  } | docker exec -i "$target_postgres" psql -X -U postgres -d "$database" -q -v ON_ERROR_STOP=1
)
