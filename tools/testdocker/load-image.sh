#!/bin/sh
# Loads the locally built worker image into the isolated test engine.
# The helper sees only the test engine socket; the host daemon is used
# once by the host CLI to write the image tar.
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

tar="$(pwd)/../h-hub-data/hhub-terminal-worker.tar"
trap 'rm -f "$tar"' EXIT
docker save -o "$tar" "$image"
docker run --rm -v "$sockvol:/run/test-docker" \
  -v "$(pwd)/../h-hub-data:/transfer" "$dev" \
  sh -c "$remote load -i /transfer/hhub-terminal-worker.tar >/dev/null"
echo "loaded $image into the isolated test engine"
