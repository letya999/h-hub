#!/bin/bash
set -euo pipefail
manifest=${1:?path to images.tsv}
directory=$(dirname "$manifest")

pull_image() {
    if ! docker pull "$1"; then
        sleep 2
        docker pull "$1"
    fi
}
if [[ -f "$directory/SHA256SUMS" ]]; then
    (cd "$directory" && sha256sum -c SHA256SUMS)
    docker load -i "$directory/dev.tar.gz"
    if [[ -z "${2:-}" ]]; then docker load -i "$directory/products.tar.gz"; fi
else
    while IFS=$'\t' read -r name image; do
        if [[ "$name" == hermes ]]; then continue; fi
        if [[ -n "${2:-}" && "$name" != "$2" ]]; then continue; fi
        [[ "$image" =~ @sha256:[0-9a-f]{64}$ ]]
        pull_image "$image"
        docker tag "$image" "hhub-$name:local"
    done < "$manifest"
fi
docker tag hhub-dev:local hhub-dev:0.0.1
docker image inspect hhub-dev:local --format '{{.Id}}' > deploy/dev-image.ref
# The controller verifies the official repository and published release digest.
if [[ -z "${2:-}" ]]; then pull_image "$(cat deploy/hermes-image.ref)"; fi
