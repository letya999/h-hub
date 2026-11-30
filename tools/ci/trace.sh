#!/bin/sh
set -eu
report_dir=${1:?report directory required}
test -s "$report_dir/tests-unit-db/tests.json"
for group in ${HHUB_E2E_GROUPS:-}; do
    test -s "$report_dir/tests-$group/tests.json"
done
set -- "$report_dir"/*/tests.json
if [ "${FULL:-false}" = true ]; then
    exec go run ./tools/tracecheck "$@"
fi
scope=$(mktemp)
trap 'rm -f "$scope"' EXIT
units=$(go test -tags hhubdb,libsqlite3 -list '^Test' ./...)
printf '%s\n' "$units" | grep '^Test' > "$scope"
for group in ${HHUB_E2E_GROUPS:-}; do
    sh tools/ci/e2e.sh "$group" --list >> "$scope"
done
go run ./tools/tracecheck -selected "$scope" "$@"
