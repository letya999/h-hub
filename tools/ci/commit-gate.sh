#!/bin/sh
set -eu

root=$(git rev-parse --show-toplevel)
git_dir=$(git rev-parse --absolute-git-dir)
cd "$root"
base=$(git rev-parse HEAD)
tree=$(git write-tree)
git_dir=$(cd "$git_dir" && pwd -P)
scratch=$(mktemp -d "$git_dir/hhub-index.XXXXXXXX")
case "$scratch" in "$git_dir"/hhub-index.????????) ;; *) exit 1 ;; esac
trap 'rm -rf -- "$scratch"' EXIT
trap 'exit 1' HUP INT TERM

git diff --binary --full-index --no-ext-diff --no-textconv --no-renames "$base" "$tree" > "$scratch/staged.patch"
snapshot="$scratch/src"
if [ "$#" -ne 0 ]; then
    git stripspace --strip-comments < "$1" > "$scratch/message"
fi

# Git can pass an alternate index to hooks for a path-limited commit.
unset $(git rev-parse --local-env-vars)
git clone --quiet --local --no-checkout -- "$root" "$snapshot"
git -C "$snapshot" update-ref --no-deref HEAD "$base"
git -C "$snapshot" read-tree "$base"
if [ -s "$scratch/staged.patch" ]; then
    git -C "$snapshot" apply --cached "$scratch/staged.patch"
fi
test "$(git -C "$snapshot" write-tree)" = "$tree"
git -C "$snapshot" checkout-index --all
if [ "$#" -ne 0 ]; then
    cp "$scratch/message" "$snapshot/.git/COMMIT_EDITMSG"
    (cd "$snapshot" && just _commit-message)
else
    (cd "$snapshot" && just _commit-snapshot)
fi
