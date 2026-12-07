#!/bin/sh
set -eu
data="$PWD/../h-hub-data"
backup=
recovery=$(mktemp -d)
cleanup() {
    status=$? cleanup_status=0
    if [ "$status" -ne 0 ] && [ "$PWD" = "${GITHUB_WORKSPACE:-}" ]; then
        docker compose -f deploy/compose.yaml --profile test ps -a >&2 ||
            echo 'Could not list rehearsal services.' >&2
        docker compose -f deploy/compose.yaml --profile test logs --no-color --tail 80 \
            channel-hub task-engine spawn-controller model-gateway >&2 ||
            echo 'Could not collect rehearsal service logs.' >&2
        docker compose -f deploy/compose.yaml exec -T postgres psql -XAt -v ON_ERROR_STOP=1 -U postgres -d channel_hub -c \
            "SELECT kind, left(body, 200) FROM mock_outbox WHERE external_id ~ '^backup-(probe-)?[0-9]{8}T[0-9]{6}Z$' ORDER BY seq DESC LIMIT 12" >&2 ||
            echo 'Could not collect synthetic backup replies.' >&2
        docker compose -f deploy/compose.yaml exec -T postgres psql -XAt -v ON_ERROR_STOP=1 -U postgres -d task_engine -c \
            "SELECT j.id, m.state, left(j.result, 200) FROM jobs AS j JOIN fsm.machines AS m ON m.kind='job' AND m.id=j.id WHERE j.input ~ '^remember marker (one|two)-backup-(probe-)?[0-9]{8}T[0-9]{6}Z$' ORDER BY j.created DESC LIMIT 6" >&2 ||
            echo 'Could not collect synthetic backup job states.' >&2
    fi
    rm -rf -- "$recovery" || cleanup_status=$?
    if [ -n "$backup" ]; then
        docker volume rm "$backup" >/dev/null || cleanup_status=$?
    fi
    exit "$((status != 0 ? status : cleanup_status))"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
backup=$(docker volume create)
docker run --rm -v "$PWD:/src:ro" -v "$recovery:/run/hhub-recovery" hhub-dev:local \
    go run ./tools/recovery keygen /run/hhub-recovery
docker run --rm -v hhub-conf:/etc/hhub:ro --entrypoint cat hhub-hubctl:local /etc/hhub/keys/operator.pub > "$recovery/operator.pub"
docker run --init --rm --network hhub --tmpfs /recovery:rw,noexec,nosuid,nodev,size=1g -v /var/run/docker.sock:/var/run/docker.sock \
    -v "$PWD:/src:ro" -v "$backup:/backup" -v "$data/secrets:/run/hhub-secrets:ro" \
    -v "$recovery/recipient:/run/hhub-recovery/recipient:ro" \
    -v hhub-conf:/etc/hhub:ro hhub-dev:local sh tools/backup/backup.sh with-session
docker run --init --rm --network none --tmpfs /recovery:rw,noexec,nosuid,nodev,size=1g -v /var/run/docker.sock:/var/run/docker.sock \
    -v "$PWD:/src:ro" -v "$backup:/backup:ro" -v "$recovery:/run/hhub-recovery:ro" \
    hhub-dev:local sh tools/backup/restore-drill.sh
