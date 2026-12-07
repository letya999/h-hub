#!/bin/bash
set -euo pipefail
full=false
code=false
groups=()
if [[ "$EVENT" != pull_request ]]; then
    full=true
fi
if [[ "$full" == true ]]; then
    code=true
else
    status=0
    git diff --quiet "${BASE:?missing PR base}" HEAD -- . \
      ':(exclude)docs/**' ':(exclude)adr/**' ':(exclude,top,glob)*.md' \
      ':(exclude,top,glob)services/*/README.md' ':(exclude,top)LICENSE' || status=$?
    case "$status" in
        0) ;;
        1) code=true ;;
        *) exit "$status" ;;
    esac
fi
for group in control hermes terminal connectors disrupt; do
    if [[ "$full" != true ]] && ! jq -e --arg group "$group" '.shared == "true" or .[$group] == "true"' <<< "$CHANGED" >/dev/null; then
        continue
    fi
    if [[ "$group" == hermes ]]; then
        groups+=(hermes-channel-a hermes-channel-b hermes-core)
    elif [[ "$group" == terminal ]]; then
        groups+=(terminal worker-start)
    elif [[ "$group" == connectors ]]; then
        groups+=(connectors public-catalog package-lock remote-mcp connector-transports connector-onboarding)
    else
        groups+=("$group")
    fi
done
e2e=false
if [[ "$code" == true && ${#groups[@]} -gt 0 ]]; then e2e=true; fi
printf 'full=%s\ncode=%s\ne2e=%s\ngroups=%s\n' "$full" "$code" "$e2e" \
    "$(jq -cn '$ARGS.positional' --args "${groups[@]}")" >> "$GITHUB_OUTPUT"
