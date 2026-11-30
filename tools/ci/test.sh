#!/bin/sh
set -eu
if [ -n "${HHUB_TEST_REPORT:-}" ]; then
    mkdir -p "$HHUB_TEST_REPORT"
    exec gotestsum --format testname --jsonfile "$HHUB_TEST_REPORT/tests.json" \
        --junitfile "$HHUB_TEST_REPORT/junit.xml" -- "$@"
fi
exec go test "$@"
