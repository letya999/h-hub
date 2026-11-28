#!/bin/sh
# Loads the locally built worker image into the isolated test engine.
# The helper sees only the test engine socket; the host daemon is used
# once by the host CLI to save the image to a private temporary file.
set -eu
export MSYS_NO_PATHCONV=1

image=hhub-terminal-worker:local
dev="hhub-dev@$(cat deploy/dev-image.ref)"
sockvol=hhub_test-docker-sock
remote='docker -H unix:///run/test-docker/docker.sock'

host_id=$(docker image inspect -f '{{.Id}}' "$image")
test_id=$(docker run --rm -v "$sockvol:/run/test-docker" "$dev" \
  $remote image inspect -f '{{.Id}}' "$image" 2>/dev/null || true)
if test "$test_id" = "$host_id"; then
  exit 0
fi

archive=$(mktemp)
trap 'rm -f "$archive"' EXIT
docker save "$image" > "$archive"
docker run --rm -i -v "$sockvol:/run/test-docker" "$dev" \
  $remote load < "$archive" >/dev/null
echo "loaded $image into the isolated test engine"
