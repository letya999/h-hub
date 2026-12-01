#!/bin/bash
set -euo pipefail

status=0
require() {
    local job=$1 expected=$2 actual
    actual=$(jq -r --arg job "$job" '.[$job].result' <<< "$RESULTS")
    if [[ "$actual" != "$expected" ]]; then
        echo "::error::$job returned $actual, expected $expected"
        status=1
    fi
    printf '| %s | %s |\n' "$job" "$actual" >> "$GITHUB_STEP_SUMMARY"
}
expected() {
    if [[ "$1" == true ]]; then echo success; else echo skipped; fi
}

printf '| Job | Result |\n|---|---|\n' >> "$GITHUB_STEP_SUMMARY"
require changes success
require static success
code=$(jq -r '.changes.outputs.code' <<< "$RESULTS")
e2e=$(jq -r '.changes.outputs.e2e' <<< "$RESULTS")
require build "$(expected "$code")"
require unit-db "$(expected "$code")"
require e2e "$(expected "$e2e")"
require rehearsal "$(expected "$REHEARSAL")"
for report in out/reports/*/tests.json; do
    [[ -f "$report" ]] || continue
    case "$report" in */tests-unit-db/*) name=unit-db;; *) name=$(basename "$(dirname "$report")");; esac
    jq -r --arg group "$name" 'select(.Action=="fail" and .Test) | "- " + $group + " · " + .Test' "$report" >> "$GITHUB_STEP_SUMMARY"
done
exit "$status"
