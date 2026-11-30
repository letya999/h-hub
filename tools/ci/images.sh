#!/bin/bash
set -euo pipefail

export IMAGE_PREFIX="ghcr.io/${GITHUB_REPOSITORY,,}/"
export IMAGE_TAG=${1:?image tag required}
export SQLCIPHER_BASE HERMES_BASE
SQLCIPHER_BASE=$(cat deploy/sqlcipher-base.ref)
HERMES_BASE=$(cat deploy/hermes-image.ref)

mkdir -p out/images
manifest=out/images/images.tsv
: > "$manifest"
targets=(services hubctl credential-broker)
options=()
for name in dev terminal-worker scripted-model hermes; do
    key=$(sh tools/ci/content-key.sh "$name")
    ref="${IMAGE_PREFIX}$name:source-$key"
    tag="${IMAGE_PREFIX}$name:$IMAGE_TAG"
    if digest=$(docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}' 2>/dev/null); then
        [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
        docker buildx imagetools create --prefer-index=false --tag "$tag" "$ref@$digest"
        printf '%s\t%s\n' "$name" "$tag@$digest" >> "$manifest"
    else
        targets+=("$name")
        options+=(--set "$name.tags+=$ref")
    fi
done

cache="${IMAGE_PREFIX}build-cache"
docker buildx bake --push --metadata-file out/build.json \
    --set "*.cache-from=type=registry,ref=$cache" \
    --set "hubctl.cache-to=type=registry,ref=$cache,mode=max" \
    "${options[@]}" "${targets[@]}"

jq -r --arg repo "$IMAGE_PREFIX" --arg tag "$IMAGE_TAG" \
   'to_entries[] | select(.value["containerimage.digest"]) |
    [.key, ($repo + .key + ":" + $tag + "@" + .value["containerimage.digest"])] | @tsv' \
   out/build.json >> "$manifest"
test -s "$manifest"
