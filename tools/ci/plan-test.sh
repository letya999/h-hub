#!/bin/bash
set -euo pipefail

plan="$PWD/tools/ci/plan.sh"
workflow=.github/workflows/ci.yml
if grep -Eq 'list-files:|\.any_files' "$workflow"; then
    echo 'Workflow must keep changed file lists out of the runner environment' >&2
    exit 1
fi
grep -Fq "branches: ['**']" "$workflow"

scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cd "$scratch"
git init -q
git config user.email gate@example.invalid
git config user.name gate-test
git commit --allow-empty -qm 'chore: seed'
export BASE GITHUB_OUTPUT
BASE=$(git rev-parse HEAD)
GITHUB_OUTPUT="$scratch/output"
mkdir docs
printf 'Documentation\n' > docs/example.md
git add docs/example.md
git commit -qm 'docs: add example'
EVENT=pull_request CHANGED='{"connectors":"true"}' bash "$plan"
grep -qx 'code=false' "$GITHUB_OUTPUT"
grep -qx 'e2e=false' "$GITHUB_OUTPUT"

printf 'package example\n' > example.go
git add example.go
git commit -qm 'feat: add example package'
: > "$GITHUB_OUTPUT"
EVENT=pull_request CHANGED='{"connectors":"true"}' bash "$plan"
grep -qx 'full=false' "$GITHUB_OUTPUT"
grep -qx 'code=true' "$GITHUB_OUTPUT"
grep -qx 'e2e=true' "$GITHUB_OUTPUT"
grep -q '^groups=.*"connector-transports"' "$GITHUB_OUTPUT"
grep -q '^groups=.*"connector-onboarding"' "$GITHUB_OUTPUT"

: > "$GITHUB_OUTPUT"
EVENT=push CHANGED='{}' bash "$plan"
grep -qx 'full=true' "$GITHUB_OUTPUT"
grep -qx 'code=true' "$GITHUB_OUTPUT"
grep -qx 'e2e=true' "$GITHUB_OUTPUT"
