#!/bin/bash
set -euo pipefail
fingerprint=$(sh tools/ci/content-key.sh dev)
ref="ghcr.io/${GITHUB_REPOSITORY,,}/dev:source-$fingerprint"
if digest=$(docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}'); then
    docker pull "$ref@$digest"
    docker tag "$ref@$digest" hhub-dev:local
else
    export SQLCIPHER_BASE
    SQLCIPHER_BASE=$(cat deploy/sqlcipher-base.ref)
    docker buildx bake --load dev
fi
