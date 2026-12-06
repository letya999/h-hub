#!/bin/sh
set -eu

# The same commands run on the workstation and in CI.
case "${1:?specify static, unit-db, fast or hooks}" in
    static)
        golangci-lint run --build-tags libsqlite3 ./...
        go test -count=1 ./tools/gates ./tools/archtest ./tools/meta ./internal/descriptor
        go run ./tools/descriptor check
        sh tools/testdocker/stand-reset-test.sh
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
    hooks)
        go test -count=1 ./tools/gates -run '^(TestRepo|TestBroken)$'
        gitleaks protect --staged
        ;;
    *) exit 2 ;;
esac
