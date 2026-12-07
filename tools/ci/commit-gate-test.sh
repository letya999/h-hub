#!/bin/sh
set -eu

gate="$PWD/tools/ci/commit-gate.sh"
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
mkdir "$scratch/bin" "$scratch/repo"
cd "$scratch/repo"
git init -q
git config user.email gate@example.invalid
git config user.name gate-test
printf 'base\n' > tracked
printf 'base\n' > removed
git add -- tracked removed
git commit -qm 'chore: seed'

printf 'ordinary index\n' > tracked
git add -- tracked
export GIT_INDEX_FILE="$scratch/alternate"
git read-tree HEAD
printf 'staged\n' > tracked
printf 'new\n' > added
git add -- tracked added
git rm --cached -q -- removed
printf 'unstaged\n' > tracked
printf 'untracked\n' > untracked

cat > "$scratch/bin/just" <<'EOF'
#!/bin/sh
set -eu
test "$*" = _commit-snapshot
test "$(cat tracked)" = staged
test "$(cat added)" = new
test ! -e removed
test ! -e untracked
git diff --quiet
test "$(git write-tree)" = "$EXPECTED_TREE"
: > "$CHECKED_FILE"
exit "$CHECK_EXIT"
EOF
chmod +x "$scratch/bin/just"
export EXPECTED_TREE CHECKED_FILE PATH
EXPECTED_TREE=$(git write-tree)
CHECKED_FILE="$scratch/checked"
PATH="$scratch/bin:$PATH"
CHECK_EXIT=0 sh "$gate"
test -f "$CHECKED_FILE"
rm -- "$CHECKED_FILE"
status=0
CHECK_EXIT=37 sh "$gate" || status=$?
test -f "$CHECKED_FILE"
test "$status" -eq 37
test "$(cat tracked)" = unstaged
test "$(git show :tracked)" = staged
unset GIT_INDEX_FILE
test "$(git show :tracked)" = 'ordinary index'
