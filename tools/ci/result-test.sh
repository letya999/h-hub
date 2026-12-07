#!/bin/bash
set -euo pipefail

script=$(cd "$(dirname "$0")" && pwd)/result.sh
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
export REHEARSAL=false
export RESULTS='{"changes":{"result":"success","outputs":{"code":"true","e2e":"true"}},"static":{"result":"success"},"build":{"result":"success"},"unit-db":{"result":"success"},"e2e":{"result":"failure"},"rehearsal":{"result":"skipped"}}'

mkdir -p "$scratch/failed/out/reports/tests-e2e-connectors" "$scratch/failed/out/reports/images"
report="$scratch/failed/out/reports/tests-e2e-connectors"
printf 'test-execution\n' > "$report/last-stage.txt"
printf 'image-pull\t7\t0\nstand-startup\t11\t0\ntest-execution\t23\t1\n' > "$report/timing.tsv"
printf 'image-build\t41\t0\n' > "$scratch/failed/out/reports/images/timing.tsv"
cat > "$report/tests.json" <<'EOF'
{"Action":"output","Package":"example/other","Test":"TestConnector","Output":"wrong package\n"}
{"Action":"output","Package":"example/connector","Test":"TestConnector","Output":"    connector_test.go:42: expected 204, got 503\n"}
{"Action":"fail","Package":"example/connector","Test":"TestConnector"}
{"Action":"output","Package":"example/channel","Test":"TestWarmHermesChannel","Output":"CI_HERMES_WARMUP_TO_FIRST_RESPONSE_SECONDS=12.500\n"}
{"Action":"run","Package":"example/hung","Test":"TestHung"}
{"Action":"pass","Package":"example/other","Test":"TestHung"}
{"Action":"output","Package":"example/hung","Test":"TestHung","Output":"panic: test timed out after 6m0s\n"}
{"Action":"fail","Package":"example/hung"}
EOF
export GITHUB_STEP_SUMMARY="$scratch/failed/summary.md"
status=0
(cd "$scratch/failed" && bash "$script") || status=$?
test "$status" -eq 1
grep -q 'example/connector/TestConnector failed' "$GITHUB_STEP_SUMMARY"
grep -q 'connector_test.go:42: expected 204, got 503' "$GITHUB_STEP_SUMMARY"
if grep -Fq 'wrong package' "$GITHUB_STEP_SUMMARY"; then exit 1; fi
grep -q '| e2e-connectors | test-execution | 7s (exit 0) | 11s (exit 0) | 23s (exit 1) |' "$GITHUB_STEP_SUMMARY"
grep -q 'Image build: 41s' "$GITHUB_STEP_SUMMARY"
grep -q 'Hermes cold first response: CI_HERMES_WARMUP_TO_FIRST_RESPONSE_SECONDS=12.500' "$GITHUB_STEP_SUMMARY"
grep -q 'Unfinished tests: TestHung' "$GITHUB_STEP_SUMMARY"
grep -q 'panic: test timed out after 6m0s' "$GITHUB_STEP_SUMMARY"

mkdir -p "$scratch/startup/out/reports/tests-e2e-connectors"
report="$scratch/startup/out/reports/tests-e2e-connectors"
printf 'stand-startup\n' > "$report/last-stage.txt"
printf 'image-pull\t7\t0\nstand-startup\t11\t1\n' > "$report/timing.tsv"
printf 'docker: unauthenticated pull rate limit\n' > "$report/stand-startup.log"
export GITHUB_STEP_SUMMARY="$scratch/startup/summary.md"
status=0
(cd "$scratch/startup" && bash "$script") || status=$?
test "$status" -eq 1
grep -q '| e2e-connectors | stand-startup | 7s (exit 0) | 11s (exit 1) | — |' "$GITHUB_STEP_SUMMARY"
grep -q 'docker: unauthenticated pull rate limit' "$GITHUB_STEP_SUMMARY"

status=0
bash "$(dirname "$script")/measure.sh" broken "$scratch/startup" sh -c 'echo exact failure; exit 17' || status=$?
test "$status" -eq 17
grep -q 'exact failure' "$scratch/startup/broken.log"

mkdir -p "$scratch/green"
export GITHUB_STEP_SUMMARY="$scratch/green/summary.md"
export RESULTS='{"changes":{"result":"success","outputs":{"code":"false","e2e":"false"}},"static":{"result":"success"},"build":{"result":"skipped"},"unit-db":{"result":"skipped"},"e2e":{"result":"skipped"},"rehearsal":{"result":"skipped"}}'
(cd "$scratch/green" && bash "$script")
grep -q '| e2e | skipped |' "$GITHUB_STEP_SUMMARY"
