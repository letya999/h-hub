#!/bin/sh
set -eu

project=${HHUB_PROJECT:?select the test installation}
prefix=${HHUB_CONTAINER_PREFIX:?select the test container prefix}
if [ "$project" = hhub ]; then
    echo "stand-reset refuses the user installation" >&2
    exit 2
fi

for id in $(docker ps -aq --filter label=hhub.managed=true); do
    networks=$(docker inspect --format '{{json .NetworkSettings.Networks}}' "$id")
    case "$networks" in
        *\"$project\"*|*\"$project-space\"*|*\"$project-connectors\"*)
            docker rm -f "$id" >/dev/null
            ;;
    esac
done

find /run/hhub-worker-slots /run/hhub-local-mcp -type s -delete 2>/dev/null || true

found=0
bad=0
for id in $(docker ps -aq --filter "name=$prefix"); do
    found=1
    name=$(docker inspect --format '{{.Name}}' "$id")
    ref=$(docker inspect --format '{{.Config.Image}}' "$id")
    image=$(docker inspect --format '{{.Image}}' "$id")
    if ! want=$(docker image inspect --format '{{.Id}}' "$ref") || [ "$image" != "$want" ]; then
        echo "STALE $name ($ref)" >&2
        bad=1
    fi
    status=$(docker inspect --format '{{.State.Status}}' "$id")
    health=$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$id")
    exitcode=$(docker inspect --format '{{.State.ExitCode}}' "$id")
    case "$status/$health/$exitcode" in
        running/none/*|running/healthy/*|exited/*/0) ;;
        *)
            echo "stand-reset: $name is $status/$health exit=$exitcode" >&2
            bad=1
            ;;
    esac
done
if [ "$found" -eq 0 ]; then
    echo "stand-reset: no $prefix containers" >&2
    exit 1
fi
exit "$bad"
