#!/bin/sh
set -eu
svc=${1:?service required}
project=${2:?project required}
case "$svc" in
    channel-hub|identity-hub|model-gateway|spawn-controller|task-engine|tool-hub)
        export CGO_ENABLED=0 ;;
    credential-broker)
        export CGO_ENABLED=1 CGO_LDFLAGS=-static
        set -- "$@" -tags libsqlite3 ;;
    *) echo "service has no Compose container: $svc" >&2; exit 2 ;;
esac
shift 2
work=$(mktemp -d)
container=
cleanup() {
    if [ -n "$container" ]; then docker rm "$container" >/dev/null; fi
    rm -rf "$work"
}
trap cleanup EXIT
go build "$@" -trimpath -o "$work/svc" "./services/$svc"
container=$(docker create "hhub-$svc:local")
docker cp "$work/svc" "$container:/svc"
image="hhub-$svc:$project-dev"
docker commit "$container" "$image" >/dev/null
printf 'services:\n  %s:\n    image: %s\n' "$svc" "$image" > /state/dev-compose.yaml
