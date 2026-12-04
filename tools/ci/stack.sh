#!/bin/sh
set -eu
docker compose -f deploy/compose.yaml up -d --wait postgres
docker compose -f deploy/compose.yaml --profile install run --rm --no-deps init
docker compose -f deploy/compose.yaml -f deploy/compose-test.yaml --profile test up -d --wait
