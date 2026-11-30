#!/bin/bash
set -euo pipefail
export SQLCIPHER_BASE HERMES_BASE
SQLCIPHER_BASE=$(cat deploy/sqlcipher-base.ref)
HERMES_BASE=$(cat deploy/hermes-image.ref)
mkdir -p out/images
docker buildx bake --load --metadata-file out/build.json
docker save hhub-dev:local | gzip -1 > out/images/dev.tar.gz
mapfile -t images < <(jq -r 'keys[] | select(. != "dev" and . != "static") | "hhub-" + . + ":local"' out/build.json)
docker save "${images[@]}" | gzip -1 > out/images/products.tar.gz
(cd out/images && sha256sum dev.tar.gz products.tar.gz > SHA256SUMS)
