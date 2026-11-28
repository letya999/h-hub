#!/bin/sh
# Starts cliproxy with a deterministic throwaway config. This proves the
# optional component's image/config wiring without a provider account.
set -eu
export MSYS_NO_PATHCONV=1

project=hhub-cliproxy-test
volume="${project}_cliproxy-auth"
img=$(cat deploy/cliproxy-image.ref) || { echo "image pin unreadable" >&2; exit 1; }
case "$img" in
  *@sha256:????????????????????????????????????????????????????????????????) ;;
  *) echo "image pin malformed: expected name@sha256:<64 hex>" >&2; exit 1 ;;
esac

docker volume create "$volume" >/dev/null
docker run --rm --entrypoint sh -v "$volume:/auth" hhub-hubctl:local -c '
set -eu
{
  printf "config-version: 8\n"
  printf "server:\n  host: \"\"\n  port: 8317\n"
  printf "access:\n  api-keys:\n    - \"not-a-secret-test-key\"\n"
  printf "oauth:\n  auth-dir: \"/root/.cli-proxy-api\"\n"
} > /auth/config.yaml
chmod 600 /auth/config.yaml
'

CLIPROXY_IMAGE="$img" docker compose -p "$project" -f deploy/compose.yaml \
  --profile cliproxy up -d --wait cliproxy >/dev/null
cid=$(CLIPROXY_IMAGE="$img" docker compose -p "$project" -f deploy/compose.yaml \
  --profile cliproxy ps -q cliproxy)
actual=$(docker inspect -f '{{.Config.Image}}' "$cid")
test "$actual" = "$img"
test "$(docker inspect -f '{{.State.Status}}' "$cid")" = running
echo "cliproxy test container $cid running with pinned image and deterministic config"
