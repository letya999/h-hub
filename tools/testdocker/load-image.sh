#!/bin/sh
set -eu

image=hhub-terminal-worker:local
remote='docker -H unix:///run/test-docker/docker.sock'
host_id=$(docker image inspect -f '{{.Id}}' "$image")
test_id=$($remote image inspect -f '{{.Id}}' "$image" 2>/dev/null || true)
if test "$test_id" = "$host_id"; then
    exit 0
fi

archive=$(mktemp)
trap 'rm -f "$archive"' EXIT
docker save -o "$archive" "$image"
$remote load -i "$archive" >/dev/null
echo "loaded $image into the isolated test engine"
