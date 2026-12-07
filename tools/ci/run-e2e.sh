#!/bin/bash
set -euo pipefail
group=${1:?group required}
report="$PWD/out/$group"
mkdir -p "$report"
dsn='postgres://postgres@postgres:5432/postgres?sslmode=disable'
stack=(--network hhub -e HHUB_TEST_DSN="$dsn" -e HHUB_ADMIN_DSN="$dsn" \
    --network-alias git-http-proof.mcp.hhub.invalid --network-alias recipe-evidence-proof.mcp.hhub.invalid \
    -v hhub-conf:/etc/hhub:ro -v hhub_hhub-space-worker-sockets:/run/hhub-worker-slots \
    -v hhub_local-mcp-sockets:/run/hhub-local-mcp -v "$PWD/../h-hub-data/secrets:/run/hhub-secrets:ro")
case "$group" in
    terminal) stack+=(-v /run/test-docker) ;;
    keyring-sources) stack=(--network none -v /run/hhub-keyring) ;;
esac
status=0
docker run --init --rm --pull never -e HHUB_PROJECT=hhub -v /var/run/docker.sock:/var/run/docker.sock \
    -e HHUB_TEST_REPORT=/report -v "$report:/report" \
    -v "$PWD:/src:ro" -v hhub-cache:/root/.cache "${stack[@]}" \
    hhub-dev:local sh tools/ci/e2e-runner.sh "$group" || status=$?
if (( status != 0 )) && [[ "$group" != keyring-sources ]]; then
    docker compose -f deploy/compose.yaml --profile test ps -a > "$report/compose-ps.txt"
    docker compose -f deploy/compose.yaml --profile test logs --no-color > "$report/compose.log"
fi
exit "$status"
