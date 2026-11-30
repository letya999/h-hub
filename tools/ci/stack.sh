#!/bin/sh
set -eu
docker compose -f deploy/compose.yaml up -d --wait postgres
docker compose -f deploy/compose.yaml --profile install run --rm --no-deps init
docker compose -f deploy/compose.yaml -f deploy/compose-test.yaml --profile test up -d --wait
docker run --init --rm -v "$PWD:/src:ro" -v /var/run/docker.sock:/var/run/docker.sock \
    -v hhub_test-docker-sock:/run/test-docker hhub-dev:local sh tools/testdocker/load-image.sh
