#!/bin/sh
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
full=$(go test -tags hhube2e -list '^Test' ./test/e2e/...)
{
    printf '%s\n' "$full" | grep '^Test'
    go test -tags hhube2e -list '^TestCellinitBootInDocker$' ./services/spawn-controller/internal/backend | grep '^Test'
    go test -tags hhubdb,libsqlite3,hhubkeyring -list '^TestSecretServiceSourceIsolationAndReplay$' ./services/credential-broker/internal/svc | grep '^Test'
} | sort > "$work/all"
for group in control hermes-channel-a hermes-channel-b hermes-core terminal worker-start connectors public-catalog package-lock remote-mcp connector-transports ssh cli web-search recipe-evidence keyring-accounts keyring-sources public-form keyring-restore disrupt; do
    sh tools/ci/e2e.sh "$group" --list >> "$work/groups"
done
sort "$work/groups" > "$work/selected"
diff -u "$work/all" "$work/selected"
