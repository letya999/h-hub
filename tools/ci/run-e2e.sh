#!/bin/bash
set -euo pipefail
group=${1:?group required}
report="$PWD/out/$group"
mkdir -p "$report"
# Share hubctl without hiding the dev image's Go module cache.
docker run --rm --entrypoint sh -v hhub-go:/go/bin hhub-hubctl:local \
    -ec 'cp /usr/local/bin/hubctl /go/bin/hubctl'
dsn='postgres://postgres@postgres:5432/postgres?sslmode=disable'
status=0
docker run --init --rm --network hhub -v /var/run/docker.sock:/var/run/docker.sock \
    -e HHUB_TEST_DOCKER_SOCK=/run/hhub-test-docker/docker.sock \
    -e HHUB_TEST_DSN="$dsn" -e HHUB_ADMIN_DSN="$dsn" \
    -e HHUB_TEST_REPORT=/report -v "$report:/report" \
    -v "$PWD:/src:ro" -v hhub-go:/go/bin -v hhub-cache:/root/.cache \
    -v hhub-conf:/etc/hhub:ro \
    -v hhub_hhub-space-worker-sockets:/run/hhub-worker-slots \
    -v hhub_local-mcp-sockets:/run/hhub-local-mcp \
    -v hhub_test-docker-sock:/run/hhub-test-docker \
    -v "$PWD/../h-hub-data/secrets:/run/hhub-secrets:ro" \
    hhub-dev:local sh tools/ci/e2e.sh "$group" || status=$?
if (( status != 0 )); then
    docker compose -f deploy/compose.yaml --profile test ps -a > "$report/compose-ps.txt"
    docker compose -f deploy/compose.yaml --profile test logs --no-color > "$report/compose.log"
fi
exit "$status"
