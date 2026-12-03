#!/bin/sh
set -eu

target=./services/credential-broker/internal/svc
tags=hhubdb,libsqlite3,hhubkeyring
name='^TestSecretService(SourceIsolationAndReplay|DeletesDiscardedDrafts)$'
if [ "${1:-run}" = list ]; then
    output=$(go test -tags "$tags" -list "$name" "$target")
    printf '%s\n' "$output" | grep -E '^Test'
    exit
fi

bus="${HHUB_PROJECT:?set the isolated test project}_keyring-proof"
test -d /run/hhub-keyring
fixture="hhub-keyring-proof-${HHUB_PROJECT}-$(date +%s)-$$"
if ! docker image inspect hhub-keyring:local >/dev/null 2>&1; then
    docker build -f deploy/keyring.Dockerfile -t hhub-keyring:local .
fi
docker run -d --network none --name "$fixture" --cap-drop ALL --security-opt no-new-privileges \
    --tmpfs /tmp --mount "type=volume,source=$bus,target=/run/hhub-keyring" \
    --entrypoint /bin/sh hhub-keyring:local -ec \
    'umask 077; printf %s fixture-keyring-unlock >/run/keyring-unlock; exec /bin/sh /usr/local/bin/hhub-keyring' >/dev/null
trap 'code=$?; if [ "$code" -ne 0 ]; then docker logs "$fixture"; fi; docker rm -f "$fixture" >/dev/null' EXIT

address=unix:path=/run/hhub-keyring/bus.sock
timeout 20 sh -ec '
    until docker exec -e "DBUS_SESSION_BUS_ADDRESS=$2" "$1" dbus-send --session --print-reply --reply-timeout=1000 \
        --dest=org.freedesktop.secrets /org/freedesktop/secrets/collection/login org.freedesktop.DBus.Properties.Get \
        string:org.freedesktop.Secret.Collection string:Locked 2>/dev/null | grep -q "boolean false"; do
        sleep 0.2
    done
' sh "$fixture" "$address"
printf '%s' '{"api_key":"fixture-external-value"}' |
    docker exec -i -e "DBUS_SESSION_BUS_ADDRESS=$address" "$fixture" secret-tool store --label='External fixture' hhub-external-id proof-external
HHUB_TEST_KEYRING_CONTAINER="$fixture" sh tools/ci/test.sh -tags "$tags" -count=1 -parallel 1 -timeout 2m -run "$name" "$target"
