#!/bin/sh
set -eu
umask 077

: "${LIVE_PROXY_KEY:?missing CLIProxyAPI client key}"
: "${LIVE_PROXY_AUTH:?missing CLIProxyAPI Devin credential JSON}"
if ! printf '%s' "$LIVE_PROXY_AUTH" | jq -e 'type == "object" and length > 0' >/dev/null 2>&1; then
    echo 'Invalid CLIProxyAPI Devin credential JSON.' >&2
    exit 1
fi
if [ "${1:-}" = --check ]; then exit 0; fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s' "$LIVE_PROXY_KEY" >"$tmp/proxy.key"
printf '%s' "$LIVE_PROXY_AUTH" >"$tmp/devin-live.json"
unset LIVE_PROXY_KEY LIVE_PROXY_AUTH

jq -n --rawfile key "$tmp/proxy.key" '{
    "config-version": 8,
    server: {host: "", port: 8317},
    access: {"api-keys": [$key]},
    oauth: {"auth-dir": "/root/.cli-proxy-api"}
}' >"$tmp/config.yaml"

check_model() {
    docker run --rm -v hhub_cliproxy-auth:/auth -v "$tmp:/seed:ro" --entrypoint sh \
        hhub-hubctl:local -ec 'cp /seed/config.yaml /seed/devin-live.json /auth/' || return
    docker run --rm -i --network hhub -v hhub-conf:/etc/hhub:ro \
        hhub-hubctl:local secret set cliproxy-key <"$tmp/proxy.key" || return
    sh tools/cliproxy/up.sh || return
    sh tools/cliproxy/chat-real.sh "live_${GITHUB_RUN_ID}_${GITHUB_RUN_ATTEMPT}" \
        'Reply with exactly: live provider reached'
}

status=0
check_model >"$tmp/model.log" 2>&1 || status=$?
jq -r '.. | strings | select(length >= 8)' "$tmp/devin-live.json" >"$tmp/auth-values"
docker logs cliproxy >>"$tmp/model.log" 2>&1 || status=1
docker logs model-gateway >>"$tmp/model.log" 2>&1 || status=1
if grep -Fq -f "$tmp/proxy.key" "$tmp/model.log" || grep -Fq -f "$tmp/auth-values" "$tmp/model.log"; then
    echo 'A provider credential appeared in captured output.'
    exit 1
fi
if [ "$status" -ne 0 ] || ! grep -Fixq 'live provider reached' "$tmp/model.log"; then
    echo 'The real model conversation failed. Provider output was kept private.'
    exit 1
fi
echo 'The model-gateway conversation through CLIProxyAPI passed.'
