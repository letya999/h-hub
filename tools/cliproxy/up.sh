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

project=${HHUB_PROJECT:-hhub}
case "$project" in
  *[!a-z0-9_-]*|"") echo "invalid Compose project: $project" >&2; exit 1 ;;
esac
export HHUB_PROJECT="$project" CLIPROXY_IMAGE="$img"
overlay=".local/cliproxy-$project.yaml"
mkdir -p .local
if [ ! -f "$overlay" ]; then
  (set -C; printf 'services: {}\n' > "$overlay")
fi

set -- -f deploy/compose.yaml -f "$overlay" --profile cliproxy
docker compose "$@" up -d --no-deps --wait cliproxy >/dev/null
cid=$(docker compose "$@" ps -q cliproxy)
actual=$(docker inspect -f '{{.Config.Image}}' "$cid")
test "$actual" = "$img"
echo "cliproxy up on hhub-egress (devin route upstream, pinned image verified)"
