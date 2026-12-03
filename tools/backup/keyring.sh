project=${HHUB_PROJECT:-hhub}
case "$project" in ''|*[!a-z0-9-]*) echo 'invalid source installation name' >&2; exit 1 ;; esac
source_name() {
  if test "$project" = hhub; then printf '%s\n' "$1"; else printf '%s-%s\n' "$project" "$1"; fi
}
source_volume() {
  printf '%s_%s\n' "$project" "${1#hhub_}"
}
source_pg=$(source_name postgres)
source_broker=$(source_name credential-broker)
recovery_services="identity-hub task-engine channel-hub spawn-controller model-gateway tool-hub memory-hub egress-gateway ingress-gateway credential-broker"

recovery_tmpfs() {
  test "$(stat -f -c %T /recovery)" = tmpfs || { echo 'backup recovery staging requires /recovery on tmpfs' >&2; return 1; }
  mktemp -d /recovery/hhub.XXXXXXXX
}

recovery_tool() {
  go run ./tools/recovery "$@"
}

catalog_pins() (
  set -o pipefail
  docker exec -i "$1" psql -X -U postgres -d tool_hub -Atq -v ON_ERROR_STOP=1 <<'SQL' | recovery_tool catalog
SELECT coalesce(jsonb_agg(jsonb_build_object(
  'Connector', c.id, 'Request', c.request_id, 'Owner', c.owner, 'Space', c.space, 'Recipe', c.recipe_key,
  'CatalogDigest', r.digest, 'Draft', c.draft) ORDER BY c.request_id), '[]')
FROM connector_slots slot JOIN connectors c ON c.id=slot.connector AND c.owner=slot.owner AND c.space=slot.space
JOIN fsm.machines m ON m.kind='connector' AND m.id=c.id AND m.state='live'
JOIN recipe_catalog r ON (r.registry||':'||r.name||'@'||r.version)=c.recipe_key
WHERE c.request_id<>'' AND c.draft IS NOT NULL;
SQL
)

backup_digest() {
  result=$(sha256sum "$1/backup.age")
  printf '%s\n' "${result%% *}"
}

select_backup() {
  case "${1:-latest}" in
    latest)
      for bundle in /backup/[0-9]*; do
        if test -f "$bundle/backup.age"; then latest=$bundle; fi
      done
      test -n "${latest:-}" && printf '%s\n' "$latest"
      ;;
    *[!0-9TZ]*) return 1 ;;
    *) test -f "/backup/$1/backup.age" && printf '/backup/%s\n' "$1" ;;
  esac
}

record_images() {
  for svc in postgres $recovery_services; do
    image=$(docker inspect -f '{{.Image}}' "$(source_name "$svc")")
    printf '%s %s\n' "$svc" "$image"
  done
  image=$(docker inspect -f '{{range .Config.Env}}{{$pair := split . "="}}{{if eq (index $pair 0) "HHUB_RUNTIME_IMAGE"}}{{index $pair 1}}{{end}}{{end}}' "$(source_name spawn-controller)")
  test -n "$image"
  printf 'harness-runtime %s\n' "$(docker image inspect -f '{{.Id}}' "$image")"
}

restore_image() {
  image=$(awk -v service="$1" '$1 == service {print $2}' "$dir/images")
  printf '%s\n' "$image" | grep -Eq '^sha256:[a-f0-9]{64}$' || {
    echo "missing pinned restore image for $1" >&2; return 1;
  }
  docker image inspect "$image" >/dev/null
  printf '%s\n' "$image"
}
