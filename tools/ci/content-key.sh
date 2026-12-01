#!/bin/sh
set -eu
name=${1:?image name required}
case "$name" in
    dev) set -- deploy/dev.Dockerfile deploy/sqlcipher-base.ref go.mod go.sum .dockerignore ;;
    terminal-worker) set -- deploy/svc.Dockerfile deploy/terminal-worker.Dockerfile cmd/cellinit shared contracts go.mod go.sum .dockerignore ;;
    scripted-model) set -- deploy/svc.Dockerfile test/scripted-model go.mod go.sum .dockerignore ;;
    hermes) set -- deploy/svc.Dockerfile deploy/hermes-image.ref ;;
    *) exit 2 ;;
esac
files=$(git ls-tree -r HEAD -- docker-bake.hcl "$@")
test -n "$files"
printf '%s\n' "$files" | sha256sum | cut -d ' ' -f 1
