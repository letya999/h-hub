#!/bin/bash
set -uo pipefail

phase=${1:?phase required}
report=${2:?report directory required}
shift 2
mkdir -p "$report"
printf '%s\n' "$phase" > "$report/last-stage.txt"
started=$(date +%s)
status=0
"$@" 2>&1 | tee "$report/$phase.log" || status=$?
elapsed=$(( $(date +%s) - started ))
printf '%s\t%s\t%s\n' "$phase" "$elapsed" "$status" >> "$report/timing.tsv"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    printf '%s: %ss (exit %s)\n' "$phase" "$elapsed" "$status" >> "$GITHUB_STEP_SUMMARY"
fi
exit "$status"
