#!/bin/sh
set -euo pipefail
umask 077
. /src/tools/backup/keyring.sh
started=$(date -u +%s)
scratch=$(recovery_tmpfs)
trap 'rm -rf "$scratch"' EXIT
dir="$scratch/data"
mkdir "$dir"
bundle=$(select_backup "${1:-latest}")
recovery_tool open "$bundle" "$dir" /run/hhub-recovery/identity /run/hhub-recovery/operator.pub
backup_id=$(backup_digest "$bundle")
(cd "$dir" && sha256sum -c SHA256SUMS >/dev/null)
# Reject a backup without the broker snapshot and session manifest.
for f in broker-db-key broker-snapshot.db broker-connections.txt session-volumes session-probe; do
  if test ! -f "$dir/$f"; then echo "backup misses $f" >&2; exit 1; fi
done
verify_backup_member() {
  test -f "$dir/$1"
  hash_line=$(sha256sum "$dir/$1")
  grep -Fxq "${hash_line%% *}  $1" "$dir/SHA256SUMS"
}
for dump in "$dir"/db/*.dump; do
  base=${dump##*/}
  grep -Fxq "${base%.dump}" "$dir/databases"
done
workspace_format=0
if test -e "$dir/workspace-format" || test -e "$dir/workspace.tar.gz" || test -e "$dir/skill-projections.tar.gz" || test -e "$dir/skill-revisions.tar.gz"; then
  verify_backup_member workspace-format
  verify_backup_member workspace.tar.gz
  workspace_format=$(cat "$dir/workspace-format")
  case "$workspace_format" in
    1) test ! -e "$dir/skill-projections.tar.gz" ;;
    2) verify_backup_member skill-projections.tar.gz ;;
    3) verify_backup_member skill-revisions.tar.gz ;;
    *) echo 'restore drill: unsupported workspace backup format' >&2; exit 1 ;;
  esac
else
  echo 'restore drill: pre-workspace backup, user files cannot be verified' >&2
fi
if test -e "$dir/skill-probe"; then
  verify_backup_member skill-probe
  if test -s "$dir/skill-probe"; then
    test "$workspace_format" = 2 || test "$workspace_format" = 3
    test -s "$dir/session-probe"
  fi
fi
if grep -qx memory_hub "$dir/databases" || test -e "$dir/memory-vault.tar.gz"; then
  verify_backup_member db/memory_hub.dump
  verify_backup_member memory-vault.tar.gz
fi
id="$(date -u +%s)-$$"
net="hhub-restore-$id"
pg="hhub-restore-pg-$id"
issuer="hhub-restore-issuer-$id"
task="hhub-restore-task-$id"
channel="hhub-restore-channel-$id"
spawn="hhub-restore-spawn-$id"
model="hhub-restore-model-$id"
gateway="hhub-restore-gateway-$id"
toolhub="hhub-restore-toolhub-$id"
memoryhub="hhub-restore-memoryhub-$id"
egress="hhub-restore-egress-$id"
ingress="hhub-restore-ingress-$id"
vault="hhub-restore-memory-vault-$id"
broker="hhub-restore-broker-$id"
brokerdata="hhub-restore-broker-data-$id"
render="hhub-restore-render-$id"
workspace="hhub-restore-workspace-$id"
projections="hhub-restore-skill-projections-$id"
worker_sockets="hhub_$net-worker-sockets"
operator_conf="hhub-restore-conf-$id"
registry_tool="hhub-restore-skill-transfer-$id"
restore_probe_space=
services=$recovery_services
endpoint_table=$(go run ./tools/descriptor endpoints)
catalog_sources=$(go run ./tools/descriptor catalog-sources)
web_search=$(go run ./tools/descriptor web-search)
storage=$(go run ./tools/descriptor storage)
render_pair=${storage%% *}
workspace_pair=${storage#* }
render_path=${render_pair#*:}
workspace_path=${workspace_pair#*:}
projection_pair=$(go run ./tools/descriptor skill-projections)
projection_path=${projection_pair#*:}
memory_pair=$(go run ./tools/descriptor memory-vault)
memory_path=${memory_pair#*:}
endpoint_url() {
  for item in $endpoint_table; do
    case "$item" in "$1="*) printf '%s' "${item#*=}"; return 0 ;; esac
  done
  echo "missing endpoint $1" >&2; return 1
}
endpoint_host() {
  url=$(endpoint_url "$1")
  host=${url#http://}
  printf '%s' "${host%%:*}"
}
. /src/tools/backup/sessions.sh
. /src/tools/backup/workspace.sh
. /src/tools/backup/skill-probe.sh
. /src/tools/backup/memory-files.sh
restore_hubctl() {
  docker run --rm -i --network "$net" -v "$operator_conf:/etc/hhub:ro" hhub-hubctl:local "$@"
}
while IFS= read -r space; do
  valid_session_space "$space"
  grep -Eq "^[[:xdigit:]]{64}  sessions/$space\\.tar\\.gz$" "$dir/SHA256SUMS"
done < "$dir/session-volumes"
cleanup() {
  docker rm -f "$issuer" "$task" "$channel" "$spawn" "$model" "$gateway" "$toolhub" "$memoryhub" "$egress" "$ingress" "$broker" "$pg" >/dev/null 2>&1 || true
  for runtime in $(docker ps -aq --filter "network=$net" --filter label=hhub.managed=true); do
    docker rm -f "$runtime" >/dev/null 2>&1 || true
  done
  for service in $services; do
    docker rm -f "hhub-restore-keys-$service-$id" >/dev/null 2>&1 || true
    docker volume rm "hhub-restore-keys-$service-$id" >/dev/null 2>&1 || true
  done
  docker volume rm "$brokerdata" >/dev/null 2>&1 || true
  docker volume rm "$render" >/dev/null 2>&1 || true
  docker volume rm "$workspace" >/dev/null 2>&1 || true
  docker volume rm "$projections" >/dev/null 2>&1 || true
  docker volume rm "$vault" >/dev/null 2>&1 || true
  docker volume rm "$worker_sockets" >/dev/null 2>&1 || true
  docker rm -f "$operator_conf" >/dev/null 2>&1 || true
  docker volume rm "$operator_conf" >/dev/null 2>&1 || true
  docker rm -f "$registry_tool" >/dev/null 2>&1 || true
  while IFS= read -r space; do
    docker volume rm "$net-session-$space-main" >/dev/null 2>&1 || true
  done < "$dir/session-volumes"
  if valid_session_space "$restore_probe_space"; then
    docker volume rm "$net-session-$restore_probe_space-main" >/dev/null 2>&1 || true
  fi
  docker network rm "$net" >/dev/null 2>&1 || true
  rm -rf "$scratch"
}
trap cleanup EXIT

while IFS= read -r space; do
  session_archive restore "$net-session-$space-main" < "$dir/sessions/$space.tar.gz"
done < "$dir/session-volumes"

pg_image=$(restore_image postgres)
issuer_image=$(restore_image identity-hub)
if test -n "${HHUB_RESTORE_SUBNET:-}"; then
  docker network create --subnet "$HHUB_RESTORE_SUBNET" "$net" >/dev/null
else
  docker network create "$net" >/dev/null
fi
docker run -d --rm --name "$pg" --network "$net" --network-alias postgres \
  -e POSTGRES_HOST_AUTH_METHOD=trust "$pg_image" >/dev/null
. /src/tools/backup/postgres-ready.sh
wait_postgres "$pg"

while IFS= read -r db; do
  case "$db" in
    ''|*[!a-zA-Z0-9_]* ) echo "invalid database name: $db" >&2; exit 1 ;;
  esac
  verify_backup_member "db/$db.dump"
  if test "$db" != postgres; then
    docker exec "$pg" psql -U postgres -v ON_ERROR_STOP=1 -c "CREATE ROLE $db LOGIN" >/dev/null
    docker exec "$pg" createdb -U postgres -O "$db" "$db"
    role="$db"
  else
    role=postgres
  fi
  docker exec -i "$pg" pg_restore -U postgres --transaction-size=100 --exit-on-error --role="$role" --no-owner --no-acl -d "$db" \
    < "$dir/db/$db.dump" >/dev/null
done < "$dir/databases"

# A database introduced after the backup (phase 6: model_gateway,
# phase 9: tool_hub) starts empty and migrates itself on service boot.
for db in model_gateway tool_hub memory_hub; do
  if ! grep -qx "$db" "$dir/databases"; then
    docker exec "$pg" psql -U postgres -v ON_ERROR_STOP=1 -c "CREATE ROLE $db LOGIN" >/dev/null
    docker exec "$pg" createdb -U postgres -O "$db" "$db" >/dev/null
  fi
done

mkdir "$scratch/keyring"
catalog_pins "$pg" > "$scratch/keyring/catalog.json"
cmp "$dir/catalog.json" "$scratch/keyring/catalog.json"
if test -f /run/hhub-recovery/evidence.json; then
  cp /run/hhub-recovery/evidence.json "$scratch/keyring/evidence.json"
else
  printf 'null\n' > "$scratch/keyring/evidence.json"
fi

if test -n "${REQUIRE_IDENTITY_MIGRATION:-}"; then
  version=$(docker exec "$pg" psql -U postgres -d identity_hub -tAc \
    'SELECT max(num) FROM schema_migrations')
  test "$version" = "$REQUIRE_IDENTITY_MIGRATION"
fi

go run ./cmd/keydist --conf "$dir/conf" --keys "$scratch/keys" --descriptor /src/deploy/descriptor.yaml
for service in $services; do
  vol="hhub-restore-keys-$service-$id"
  holder="$vol"
  image=$(restore_image "$service")
  docker volume create "$vol" >/dev/null
  docker create --name "$holder" -v "$vol:/etc/hhub" --entrypoint /bin/true "$image" >/dev/null
  if test -d "$scratch/keys/keys-$service"; then
    docker cp "$scratch/keys/keys-$service/." "$holder:/etc/hhub/"
  fi
  docker rm "$holder" >/dev/null
done
docker volume create "$render" >/dev/null
docker volume create "$workspace" >/dev/null
docker volume create "$projections" >/dev/null
docker volume create "$vault" >/dev/null
if test -e "$dir/memory-vault.tar.gz"; then
  memory_archive restore "$vault" < "$dir/memory-vault.tar.gz"
  copy_memory_erasure_evidence "$source_pg" "$pg" memory_hub
fi
case "$workspace_format" in
  1)
    workspace_archive restore "$workspace" < "$dir/workspace.tar.gz"
    sh /src/tools/upgrade/skill-projections-transfer.sh "$workspace" "$projections"
    ;;
  2)
    workspace_archive user-restore "$workspace" < "$dir/workspace.tar.gz"
    workspace_archive projection-restore "$projections" < "$dir/skill-projections.tar.gz"
    ;;
  3)
    workspace_archive user-restore "$workspace" < "$dir/workspace.tar.gz"
    workspace_archive revision-restore "$projections" < "$dir/skill-revisions.tar.gz"
    ;;
esac
# Current archives already carry the tool-hub catalogue and revision files.
if test "$workspace_format" != 3; then
  for service in spawn-controller tool-hub; do
    mkdir -p "$scratch/registry/services/$service/internal/svc"
    cp -R "/src/services/$service/internal/svc/migrations" "$scratch/registry/services/$service/internal/svc/"
  done
  go build -o "$scratch/registry/skill-transfer" ./tools/skill-transfer
  docker create --name "$registry_tool" --network "$net" \
    -e 'HHUB_ADMIN_DSN=postgres://postgres@postgres:5432/postgres?sslmode=disable' \
    --entrypoint /src/skill-transfer "hhub-dev@$(cat /src/deploy/dev-image.ref)" cutover >/dev/null
  docker cp "$scratch/registry/." "$registry_tool:/src/"
  docker start -a "$registry_tool"
  test "$(docker inspect -f '{{.State.ExitCode}}' "$registry_tool")" = 0
  docker rm "$registry_tool" >/dev/null
fi
skill_file_mode=migrate
if test "$workspace_format" = 3; then
  skill_file_mode=verify
fi
docker run --rm --network "$net" -v "$projections:$projection_path" "$(restore_image tool-hub)" \
  skill-files "$skill_file_mode" 'postgres://tool_hub@postgres:5432/tool_hub?sslmode=disable' "$projection_path"
docker volume create "$brokerdata" >/dev/null
docker create --name "$brokerdata" -v "$brokerdata:/data" \
  --entrypoint /bin/true "$issuer_image" >/dev/null
docker cp "$dir/broker-snapshot.db" "$brokerdata:/data/broker.db"
docker rm "$brokerdata" >/dev/null
docker volume create "$operator_conf" >/dev/null
docker create --name "$operator_conf" -v "$operator_conf:/etc/hhub" \
  --entrypoint /bin/true hhub-hubctl:local >/dev/null
docker cp "$dir/conf/." "$operator_conf:/etc/hhub/"
docker rm "$operator_conf" >/dev/null
docker run --rm -e "HHUB_ENDPOINTS=$endpoint_table" -v "$operator_conf:/etc/hhub" \
  --entrypoint /bin/sh hhub-hubctl:local -c 'printf "%s\n" "$HHUB_ENDPOINTS" > /etc/hhub/endpoints' >/dev/null
docker run -d --rm --name "$model" --network "$net" --network-alias scripted-model \
  hhub-scripted-model:local >/dev/null
docker create --name "$issuer" --network "$net" --network-alias "$(endpoint_host identity-hub)" \
  -e HHUB_SUB=identity-hub -e 'HHUB_DSN=postgres://identity_hub@postgres:5432/identity_hub?sslmode=disable' \
  -e HHUB_KEYS=/etc/hhub -e HHUB_KEK_PATH=/tmp/seal-kek \
  -v "hhub-restore-keys-identity-hub-$id:/etc/hhub:ro" "$issuer_image" >/dev/null
docker cp "$dir/seal-kek" "$issuer:/tmp/seal-kek"
docker start "$issuer" >/dev/null
docker run -d --rm --name "$task" --network "$net" --network-alias "$(endpoint_host task-engine)" \
  -e HHUB_SUB=task-engine -e 'HHUB_DSN=postgres://task_engine@postgres:5432/task_engine?sslmode=disable' \
  -e HHUB_KEYS=/etc/hhub -e "HHUB_ENDPOINTS=$endpoint_table" \
  -v "hhub-restore-keys-task-engine-$id:/etc/hhub:ro" "$(restore_image task-engine)" >/dev/null
docker run -d --rm --name "$channel" --network "$net" --network-alias "$(endpoint_host channel-hub)" \
  -e HHUB_SUB=channel-hub -e 'HHUB_DSN=postgres://channel_hub@postgres:5432/channel_hub?sslmode=disable' \
  -e HHUB_KEYS=/etc/hhub -e "HHUB_ENDPOINTS=$endpoint_table" -e HHUB_FORM_ORIGIN= \
  -v "hhub-restore-keys-channel-hub-$id:/etc/hhub:ro" "$(restore_image channel-hub)" >/dev/null
docker run -d --rm --name "$gateway" --network "$net" --network-alias "$(endpoint_host model-gateway)" \
  -e HHUB_SUB=model-gateway -e 'HHUB_DSN=postgres://model_gateway@postgres:5432/model_gateway?sslmode=disable' \
  -e HHUB_KEYS=/etc/hhub -e "HHUB_ENDPOINTS=$endpoint_table" \
  -v "hhub-restore-keys-model-gateway-$id:/etc/hhub:ro" "$(restore_image model-gateway)" >/dev/null
# The backend confines Docker inspect, remove and orphan scans to this network.
docker run -d --rm --name "$spawn" --network "$net" --network-alias "$(endpoint_host spawn-controller)" \
  -e HHUB_SUB=spawn-controller -e 'HHUB_DSN=postgres://spawn_controller@postgres:5432/spawn_controller?sslmode=disable' \
  -e HHUB_KEYS=/etc/hhub -e "HHUB_RUNTIME_IMAGE=$(restore_image harness-runtime)" \
  -e HHUB_DOCKER_SOCK=/var/run/docker.sock -e "HHUB_ENDPOINTS=$endpoint_table" \
  -e HHUB_WORKER_POLICY=/etc/hhub/worker-policy.json \
  -e "HHUB_STORAGE=$render:$render_path $workspace:$workspace_path" -e "HHUB_NETWORK=$net" \
  -e "HHUB_SKILL_PROJECTIONS=$projections:$projection_path" \
  -v "hhub-restore-keys-spawn-controller-$id:/etc/hhub:ro" \
  -v "$render:$render_path" \
  -v /var/run/docker.sock:/var/run/docker.sock \
  "$(restore_image spawn-controller)" >/dev/null
docker run -d --rm --name "$toolhub" --network "$net" --network-alias "$(endpoint_host tool-hub)" \
  -e HHUB_SUB=tool-hub -e 'HHUB_DSN=postgres://tool_hub@postgres:5432/tool_hub?sslmode=disable' \
  -e HHUB_KEYS=/etc/hhub -e "HHUB_ENDPOINTS=$endpoint_table" \
  -e HHUB_WORKER_POLICY=/etc/hhub/worker-policy.json \
  -e "HHUB_WORKSPACE_DIR=$workspace_path" -e "HHUB_SKILL_PROJECTIONS_DIR=$projection_path" \
  -v "hhub-restore-keys-tool-hub-$id:/etc/hhub:ro" \
  -v "$workspace:$workspace_path" -v "$projections:$projection_path" \
  -v "$worker_sockets:/run/hhub-worker-slots" "$(restore_image tool-hub)" >/dev/null
docker run -d --rm --name "$memoryhub" --network "$net" --network-alias "$(endpoint_host memory-hub)" \
  -e HHUB_SUB=memory-hub -e 'HHUB_DSN=postgres://memory_hub@postgres:5432/memory_hub?sslmode=disable' \
  -e HHUB_KEYS=/etc/hhub -e "HHUB_MEMORY_VAULT=$memory_path" -e "HHUB_ENDPOINTS=$endpoint_table" \
  -v "hhub-restore-keys-memory-hub-$id:/etc/hhub:ro" -v "$vault:$memory_path" "$(restore_image memory-hub)" >/dev/null
docker run -d --rm --name "$egress" --network "$net" --network-alias "$(endpoint_host egress-gateway)" \
  -e HHUB_SUB=egress-gateway -e HHUB_KEYS=/etc/hhub -e "HHUB_ENDPOINTS=$endpoint_table" -e "HHUB_CATALOG_SOURCES=$catalog_sources" \
  -e "HHUB_EGRESS_WEB_SEARCH=$web_search" \
  -v "hhub-restore-keys-egress-gateway-$id:/etc/hhub:ro" "$(restore_image egress-gateway)" >/dev/null
docker run -d --rm --name "$ingress" --network "$net" --network-alias "$(endpoint_host ingress-gateway)" \
  -e HHUB_SUB=ingress-gateway -e HHUB_KEYS=/etc/hhub -e "HHUB_ENDPOINTS=$endpoint_table" -e HHUB_FORM_ORIGIN= \
  -v "hhub-restore-keys-ingress-gateway-$id:/etc/hhub:ro" "$(restore_image ingress-gateway)" >/dev/null
# credential-broker boots only after its key opens the restored
# snapshot and PRAGMA cipher_version answers (open.go), so a green
# healthz is the cipher+open proof; the listing diff below is the
# content proof. The key travels via docker cp, never a mount.
wait_recovered_service() {
  url=$(endpoint_url "$1")
  for n in $(seq 1 30); do
    if docker run --rm --network "$net" --entrypoint /bin/sh "$issuer_image" \
        -c "wget -qO- $url/healthz" 2>/dev/null | grep -q '"ok"'; then
      return 0
    fi
    sleep 1
  done
  docker logs "$2" >&2
  return 1
}
wait_recovered_service identity-hub "$issuer"
wait_recovered_service spawn-controller "$spawn"
docker create --name "$broker" --network "$net" --network-alias "$(endpoint_host credential-broker)" \
  -e HHUB_SUB=credential-broker -e HHUB_KEYS=/etc/hhub -e "HHUB_ENDPOINTS=$endpoint_table" \
  -e HHUB_DB_PATH=/data/broker.db -e HHUB_DB_KEY=/tmp/broker-db-key \
  -e HHUB_KEK_PATH=/tmp/seal-kek \
  -v "hhub-restore-keys-credential-broker-$id:/etc/hhub:ro" \
  -v "$brokerdata:/data" "$(restore_image credential-broker)" recovery-serve "$backup_id" /tmp/keyring >/dev/null
docker cp "$dir/broker-db-key" "$broker:/tmp/broker-db-key"
docker cp "$dir/seal-kek" "$broker:/tmp/seal-kek"
docker cp "$scratch/keyring" "$broker:/tmp/keyring"
docker start "$broker" >/dev/null
for pair in "identity-hub:$issuer" "task-engine:$task" "channel-hub:$channel" "spawn-controller:$spawn" "model-gateway:$gateway" "tool-hub:$toolhub" "memory-hub:$memoryhub" "egress-gateway:$egress" "ingress-gateway:$ingress" "credential-broker:$broker"; do
  wait_recovered_service "${pair%%:*}" "${pair#*:}"
done
docker logs "$broker" | grep -E '^\{"Retained":[0-9]+,"Reauthorize":[0-9]+,"Relink":[0-9]+\}$'
conns=$(docker run --rm --network "$net" -v "$operator_conf:/etc/hhub:ro" \
  hhub-hubctl:local secret list)
if test "$conns" != "$(cat "$dir/broker-connections.txt")"; then
  echo 'restored broker connections differ from backup' >&2; exit 1
fi
if test -s "$dir/session-probe"; then
  read -r probe space < "$dir/session-probe"
  grep -Fxq "$space" "$dir/session-volumes"
  answer=$(docker run --rm --network "$net" -v "$operator_conf:/etc/hhub:ro" \
    hhub-hubctl:local chat "$probe" 'recall my markers')
  case "$answer" in
    *"answer: markers one-$probe/two-$probe"*) echo 'restore drill: conversation resumed with both saved markers' ;;
    *) echo 'restore drill: restored Hermes did not recall both markers' >&2; exit 1 ;;
  esac
  if test "$workspace_format" != 0; then
    runtime=$(workspace_probe_container "$net" "$space")
    contents=$(docker exec "$runtime" sh -ec 'test ! -L "$1"; cat "$1"' sh "$workspace_probe_file")
    if test "$contents" != "$probe"; then
      echo 'restore drill: pre-backup workspace probe has changed' >&2
      exit 1
    fi
    echo 'restore drill: pre-backup workspace file recovered through restored runtime'
    if test -s "$dir/skill-probe"; then
      verify_skill_probe "$dir/skill-probe" "$probe" "$space" "$runtime"
    fi
  fi
fi
probe="restoreprobe-$id"
registration=$(docker run --rm --network "$net" -v "$operator_conf:/etc/hhub:ro" \
  hhub-hubctl:local user add "$probe")
set -- $registration
test "$#" -eq 3 && test "$1" = "$probe"
restore_probe_space=$2
linked=$(docker run --rm --network "$net" -v "$operator_conf:/etc/hhub:ro" \
  hhub-hubctl:local chat "$probe" "/start $3")
case "$linked" in *"Account linked"*) ;; *) echo 'restore link produced no answer' >&2; exit 1 ;; esac
answer=$(docker run --rm --network "$net" -v "$operator_conf:/etc/hhub:ro" \
  hhub-hubctl:local chat "$probe" 'restore probe')
case "$answer" in *"answer: restore probe"*) ;; *) echo 'restore message produced no answer' >&2; exit 1 ;; esac
printf 'restore drill: %s databases restored; backed-up KEK decrypted; broker snapshot opened (%s connections); message answered\n' \
  "$(wc -l < "$dir/databases")" "$(printf '%s' "$conns" | grep -c .)"
point=$(cat "$dir/restore-point")
printf 'restore drill: point=%s duration_seconds=%s possible_loss_window_seconds=%s\n' \
  "$(date -u -d "@$point" +%Y-%m-%dT%H:%M:%SZ)" "$(($(date -u +%s) - started))" "$((started - point))"
