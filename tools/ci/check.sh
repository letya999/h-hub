#!/bin/sh
set -eu

# The same commands run on the workstation and in CI.
case "${1:?specify static, unit-db, fast or commit}" in
    static)
        golangci-lint run --build-tags libsqlite3 ./...
        case "${BASE:-}" in
            0000000000000000000000000000000000000000) BASE= ;;
        esac
        go test -count=1 ./tools/gates -args -commit-base "${BASE:-}" -commit-head "${POLICY_HEAD:-}"
        go test -count=1 ./tools/archtest ./tools/meta ./internal/descriptor
        go run ./tools/descriptor check
        sh tools/testdocker/stand-reset-test.sh
        sh tools/ci/commit-gate-test.sh
        if ! dead=$(deadcode -test -tags hhubdb,libsqlite3,hhube2e,hhubkeyring,hhubload,hhubformhpke ./... 2>&1); then
            printf '%s\n' "$dead" >&2
            exit 1
        fi
        if [ -n "$dead" ]; then
            printf '%s\n' "$dead" >&2
            exit 1
        fi
        ;;
    unit-db)
        sh tools/ci/test.sh -race -count=1 -tags hhubdb,libsqlite3 ./...
        ;;
    fast)
        go vet -tags hhubdb,libsqlite3,hhube2e,hhubkeyring,hhubload,hhubformhpke ./...
        if ! dead=$(deadcode -test -tags hhubdb,libsqlite3,hhube2e,hhubkeyring,hhubload,hhubformhpke ./... 2>&1); then
            printf '%s
' "$dead" >&2
            exit 1
        fi
        if [ -n "$dead" ]; then
            printf '%s
' "$dead" >&2
            exit 1
        fi
        packages=$(go list ./... | grep -v '/tools/proof$')
        sh tools/ci/test.sh -race -count=1 -tags hhubdb,libsqlite3 $packages
        ;;
    commit)
        gitleaks git --staged --redact .
        golangci-lint run --build-tags libsqlite3 ./...
        go vet -tags libsqlite3 ./...
        go test -count=1 ./tools/gates ./tools/archtest
        changes=$(git diff --cached --no-renames --name-only)
        newline='
'
        case "$newline$changes$newline" in
            *"$newline"go.mod"$newline"*|*"$newline"go.sum"$newline"*|*'"'*)
                exec go test -tags libsqlite3 ./...
                ;;
        esac
        directories=$(go list -tags libsqlite3 -f '{{.Dir}}' ./...)
        set --
        for directory in $directories; do
            relative=${directory#"$PWD"/}
            case "$newline$changes" in
                *"$newline$relative/"*) set -- "$@" "$directory" ;;
            esac
        done
        if [ "$#" -gt 0 ]; then
            go test -tags libsqlite3 "$@"
        fi
        ;;
    *) exit 2 ;;
esac
