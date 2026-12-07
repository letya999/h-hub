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

fixture=${HHUB_TEST_KEYRING_CONTAINER:?run the keyring-sources group through the e2e runner}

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
