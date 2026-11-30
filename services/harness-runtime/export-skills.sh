#!/bin/sh
set -eu

image=${1:?provide the runtime image pin}
out=${2:?provide the artifact directory}
mkdir -p "$out"
printf '%s\n' "$image" >"$out/image.ref"
tar -czf "$out/harness-bundled.tar.gz" -C /opt/hermes/skills .
tar -czf "$out/harness-optional.tar.gz" -C /opt/hermes/optional-skills .
