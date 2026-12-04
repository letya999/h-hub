#!/bin/sh
set -eu
svc=${1:?service required}
shift
case "$svc" in
    channel-hub|egress-gateway|identity-hub|ingress-gateway|memory-hub|model-gateway|spawn-controller|task-engine|tool-hub)
        export CGO_ENABLED=0 ;;
    credential-broker)
        export CGO_ENABLED=1 CGO_LDFLAGS=-static
        set -- "$@" -tags libsqlite3 ;;
    *) echo "service has no Compose container: $svc" >&2; exit 2 ;;
esac
mkdir -p /state/dev-bin
work=$(mktemp -d /state/dev-bin/.build.XXXXXX)
trap 'rm -rf "$work"' EXIT
go build "$@" -trimpath -o "$work/svc" "./services/$svc"
mv "$work/svc" "/state/dev-bin/$svc"
cat > "$work/compose.yaml" <<EOF
services:
  $svc:
    volumes:
      - type: bind
        source: \${HHUB_DATA_DIR}/dev-bin/$svc
        target: /svc
        read_only: true
        bind:
          create_host_path: false
EOF
mv "$work/compose.yaml" /state/dev-compose.yaml
