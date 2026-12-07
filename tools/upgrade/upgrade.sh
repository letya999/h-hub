#!/bin/sh
# Live-installation upgrade: drain active runtimes, activate the new
# service images (compose up --wait), smoke the stack, and roll back to
# the recorded previous pins on any failure. Services migrate their own
# schemas forward on boot; rollback is a redeploy of the saved pins.
set -eu
export MSYS_NO_PATHCONV=1

export HHUB_PROJECT=${HHUB_PROJECT:-hhub}
prefix="$HHUB_PROJECT-"
if [ "$HHUB_PROJECT" = hhub ]; then prefix=; fi
export HHUB_CONTAINER_PREFIX="$prefix"
export COMPOSE_FILE=${COMPOSE_FILE:-deploy/compose.yaml}

if ! docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "${prefix}tool-hub" \
    | grep -q '^HHUB_SKILL_PROJECTIONS_DIR='; then
  echo 'Upgrade across the skill writer switch requires the offline skill cutover.' >&2
  exit 1
fi
previous_services="identity-hub task-engine channel-hub spawn-controller model-gateway tool-hub credential-broker"
services="$previous_services memory-hub egress-gateway ingress-gateway"
for s in memory-hub egress-gateway ingress-gateway; do
  if docker inspect "$prefix$s" >/dev/null 2>&1; then
    previous_services="$previous_services $s"
  fi
done
prev="$(mktemp)"
trap 'rm -f "$prev"' EXIT
for s in $previous_services; do
  printf '%s %s\n' "$s" "$(docker inspect -f '{{.Image}}' "$prefix$s")"
done >"$prev"

# drain: every space runtime goes down before the swap
spaces="$(docker exec "${prefix}postgres" psql -U postgres -d spawn_controller -At \
  -c "SELECT owner||':'||id FROM spaces")"
for row in $spaces; do
  o=${row%%:*}; sp=${row#*:}
  docker run --rm --network "$HHUB_PROJECT" -v "$HHUB_PROJECT-conf:/etc/hhub:ro" \
    hhub-hubctl:local user runtime-drain "$o" "$sp" >/dev/null
done

activate() {
  docker compose --profile install run --rm --no-deps init &&
    docker compose run --rm --no-deps keydist &&
    docker compose stop channel-hub &&
    docker compose up -d --wait --no-deps task-engine &&
    sh tools/upgrade/conversation-transfer.sh &&
    docker compose up -d --wait
}

devimg="${HHUB_DEV_IMAGE:-hhub-dev@$(cat deploy/dev-image.ref)}"
probe="upgrade-probe-$$"
hctl() {
  docker run --rm --network "$HHUB_PROJECT" -v "$HHUB_PROJECT-conf:/etc/hhub:ro" \
    hhub-hubctl:local "$@"
}
smoke() {
  for s in $services; do
    docker run --rm --network "$HHUB_PROJECT" "$devimg" \
      wget -qO- "http://$s:9000/healthz" \
      | grep -q '"ok"' || return 1
  done
  row="$(hctl user add "$probe")" || return 1
  code="$(printf '%s' "$row" | awk '{print $3}')"
  test -n "$code" || return 1
  hctl chat "$probe" "/start $code" >/dev/null || return 1
  hctl chat "$probe" 'upgrade smoke' | grep -q 'answer: upgrade smoke'
}

if activate && smoke; then
  echo "upgrade: new images active, smoke green"
  exit 0
fi

echo "upgrade: activation or smoke failed; restoring previous pins" >&2
while read -r s img; do
  docker tag "$img" "hhub-$s:${HHUB_IMAGE_TAG:-local}"
done <"$prev"
for s in memory-hub egress-gateway ingress-gateway; do
  if ! grep -q "^$s " "$prev"; then docker compose stop "$s"; fi
done
docker compose up -d --wait --no-deps $previous_services
echo "upgrade: rolled back" >&2
exit 1
