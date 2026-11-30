#!/bin/bash
set -euo pipefail
if [[ "$(docker info --format '{{.CgroupDriver}} {{.CgroupVersion}}')" == 'cgroupfs 2' ]]; then
    exit 0
fi
config=/etc/docker/daemon.json
staged=$(mktemp)
trap 'rm -f "$staged"' EXIT
if [[ -e "$config" ]]; then
    sudo cat "$config"
else
    printf '{}\n'
fi | jq '."exec-opts" = ([."exec-opts"[]? | select(startswith("native.cgroupdriver=") | not)] + ["native.cgroupdriver=cgroupfs"])' > "$staged"
sudo install -m 0644 "$staged" "$config"
sudo systemctl restart docker
test "$(docker info --format '{{.CgroupDriver}} {{.CgroupVersion}}')" = 'cgroupfs 2'
