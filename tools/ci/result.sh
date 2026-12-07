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
    while IFS=$'\t' read -r package failed; do
        [[ -n "$failed" ]] || continue
        printf '\n**%s: %s/%s failed**\n\n' "$name" "$package" "$failed" >> "$GITHUB_STEP_SUMMARY"
        jq -r --arg package "$package" --arg test "$failed" \
            'select(.Action=="output" and .Package==$package and .Test==$test) | .Output' "$report" |
            tail -n 12 | jq -Rr '"    " + .[:400]' >> "$GITHUB_STEP_SUMMARY"
    done < <(jq -r 'select(.Action=="fail" and .Test) | [.Package,.Test] | @tsv' "$report" | sort -u)
    while IFS= read -r package; do
        pending=$(jq -s -r --arg package "$package" 'map(select(.Package==$package)) |
            ([.[] | select(.Action=="run" and .Test) | .Test] -
            [.[] | select((.Action=="pass" or .Action=="fail" or .Action=="skip") and .Test) | .Test]) |
            unique | join(", ")' "$report")
        if [[ -z "$pending" ]] && jq -e --arg package "$package" \
            'select(.Action=="fail" and .Package==$package and .Test)' "$report" >/dev/null; then
            continue
        fi
        printf '\n**%s: %s failed**\n\n' "$name" "$package" >> "$GITHUB_STEP_SUMMARY"
        if [[ -n "$pending" ]]; then
            printf 'Unfinished tests: %s\n\n' "$pending" >> "$GITHUB_STEP_SUMMARY"
        fi
        jq -r --arg package "$package" 'select(.Action=="output" and .Package==$package) | .Output' "$report" |
            awk '/panic: test timed out/{print; found=1} { lines[NR%8]=$0 } END {
                if (!found) for (i=(NR>8 ? NR-7 : 1); i<=NR; i++) print lines[i%8]
            }' | jq -Rr '"    " + .[:400]' >> "$GITHUB_STEP_SUMMARY"
    done < <(jq -r 'select(.Action=="fail" and (.Test==null)) | .Package' "$report" | sort -u)
done

printf '\n| Group | Last reached stage | Image pull | Stand startup | Test execution |\n|---|---|---:|---:|---:|\n' >> "$GITHUB_STEP_SUMMARY"
for dir in out/reports/tests-*; do
    [[ -d "$dir" ]] || continue
    name=${dir##*/tests-}
    stage=$(cat "$dir/last-stage.txt" 2>/dev/null || echo 'not recorded')
    pull='—'; stand='—'; tests='—'
    if [[ -f "$dir/timing.tsv" ]]; then
        while IFS=$'\t' read -r phase seconds exit_code; do
            case "$phase" in
                image-pull) pull="${seconds}s (exit $exit_code)" ;;
                stand-startup) stand="${seconds}s (exit $exit_code)" ;;
                test-execution) tests="${seconds}s (exit $exit_code)" ;;
            esac
        done < "$dir/timing.tsv"
    fi
    printf '| %s | %s | %s | %s | %s |\n' "$name" "$stage" "$pull" "$stand" "$tests" >> "$GITHUB_STEP_SUMMARY"
done
for dir in out/reports/tests-*; do
    [[ -f "$dir/last-stage.txt" ]] || continue
    name=${dir##*/tests-}
    stage=$(cat "$dir/last-stage.txt")
    if [[ ! -s "$dir/tests.json" && -f "$dir/$stage.log" ]]; then
        printf '\n**%s: %s log**\n\n' "$name" "$stage" >> "$GITHUB_STEP_SUMMARY"
        tail -n 8 "$dir/$stage.log" | jq -Rr '"    " + .[:400]' >> "$GITHUB_STEP_SUMMARY"
    fi
done
if [[ -f out/reports/images/timing.tsv ]]; then
    awk -F '\t' '$1=="image-build" {printf "\nImage build: %ss (exit %s)\n", $2, $3}' \
        out/reports/images/timing.tsv >> "$GITHUB_STEP_SUMMARY"
fi
for report in out/reports/tests-*/tests.json; do
    [[ -f "$report" ]] || continue
    jq -r 'select(.Action=="output" and (.Output | contains("CI_HERMES_WARMUP_TO_FIRST_RESPONSE_SECONDS="))) | .Output | sub("\\n$"; "")' "$report" |
        tail -n 1 | sed 's/^/Hermes cold first response: /' >> "$GITHUB_STEP_SUMMARY"
done
exit "$status"
