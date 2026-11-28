#!/bin/sh
# Starts the pinned cliproxy upstream on the egress network, reachable
# only from model-gateway. Prerequisite: tools/cliproxy/init.sh and a
# completed tools/cliproxy/login.sh session.
set -eu
export MSYS_NO_PATHCONV=1

img=$(cat deploy/cliproxy-image.ref) || { echo "image pin unreadable" >&2; exit 1; }
case "$img" in
  *@sha256:????????????????????????????????????????????????????????????????) ;;
  *) echo "image pin malformed: expected name@sha256:<64 hex>" >&2; exit 1 ;;
esac

# A container created by the pre-compose launcher owns the same network alias.
docker rm -f cliproxy >/dev/null 2>&1 || true
CLIPROXY_IMAGE="$img" docker compose -f deploy/compose.yaml --profile cliproxy up -d --wait cliproxy >/dev/null
cid=$(CLIPROXY_IMAGE="$img" docker compose -f deploy/compose.yaml --profile cliproxy ps -q cliproxy)
actual=$(docker inspect -f '{{.Config.Image}}' "$cid")
test "$actual" = "$img"
echo "cliproxy up on hhub-egress (devin route upstream, pinned image verified)"
