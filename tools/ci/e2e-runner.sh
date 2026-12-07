#!/bin/sh
set -eu

group=${1:?specify an e2e group}
project=${HHUB_PROJECT:?select the running test installation}
work=$(mktemp -d)
fixture_label="org.hhub.test-runner=$HOSTNAME"
test_pid=

cleanup() {
    result=$?
    if [ -n "$test_pid" ]; then
        kill "$test_pid" 2>/dev/null || true
        wait "$test_pid" 2>/dev/null || true
    fi
    case "$group" in
        terminal|keyring-sources)
            if fixtures=$(docker ps -aq --filter "label=$fixture_label"); then
                for fixture in $fixtures; do
                    if [ "$result" -ne 0 ]; then docker logs --tail 40 "$fixture" >&2 || true; fi
                    if ! docker rm -fv "$fixture" >/dev/null; then result=1; fi
                done
            else
                result=1
            fi ;;
    esac
    rm -rf "$work"
    exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

stack_container() {
    docker ps "$@" --filter "label=com.docker.compose.project=$project" \
        --filter "label=com.docker.compose.service=$service" -q
}

prepare_stack() {
    model=$(service=scripted-model stack_container)
    egress=$(service=egress-gateway stack_container)
    keydist=$(service=keydist stack_container -a)
    # scripted-model proves the test profile; the private SSH peer is only
    # ever set by deploy/compose-test.yaml.
    if [ -z "$model" ] || [ -z "$egress" ] || [ -z "$keydist" ] ||
        ! docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$egress" |
            grep -q '^HHUB_EGRESS_PRIVATE_PEERS=ssh=ssh-proof:2222'; then
        echo "e2e: $project must already be running with deploy/compose-test.yaml and the test profile" >&2
        exit 2
    fi
    docker cp "$keydist:/usr/local/bin/hubctl" "$work/hubctl"
    export PATH="$work:$PATH"
}

start_fixture() {
    socket_dir=$1
    shift
    volume=$(docker inspect --format "{{range .Mounts}}{{if eq .Destination \"$socket_dir\"}}{{.Name}}{{end}}{{end}}" "$HOSTNAME")
    test -n "$volume"
    docker run -d --network none --label "$fixture_label" --restart=no \
        --mount "type=volume,source=$volume,target=$socket_dir" "$@"
}

prepare_terminal() {
    start_fixture /run/test-docker --privileged --memory 512m --cpus 1 --pids-limit 512 \
        -v /var/lib/docker "ghcr.io/letya999/h-hub/dev@$(cat deploy/test-docker-image.ref)" \
        dockerd -H unix:///run/test-docker/docker.sock >/dev/null
    timeout 30 sh -ec 'until docker -H unix:///run/test-docker/docker.sock info >/dev/null 2>&1; do sleep 0.2; done'
    sh tools/testdocker/load-image.sh
    export HHUB_TEST_DOCKER_SOCK=/run/test-docker/docker.sock
}

prepare_keyring() {
    HHUB_TEST_KEYRING_CONTAINER="hhub-keyring-proof-$HOSTNAME"
    start_fixture /run/hhub-keyring --name "$HHUB_TEST_KEYRING_CONTAINER" --pull never \
        --memory 128m --cpus 1 --pids-limit 64 --cap-drop ALL --security-opt no-new-privileges \
        --tmpfs /tmp --entrypoint /bin/sh hhub-keyring:local -ec \
        'umask 077; printf %s fixture-keyring-unlock >/run/keyring-unlock; exec /bin/sh /usr/local/bin/hhub-keyring' >/dev/null
    export HHUB_TEST_KEYRING_CONTAINER
}

run_group() {
    case "$group" in
        keyring-sources) prepare_keyring ;;
        terminal) prepare_stack; prepare_terminal ;;
        *)
            prepare_stack
            if [ "$group" = keyring-restore ]; then docker image inspect hhub-keyring:local >/dev/null; fi ;;
    esac
    exec sh tools/ci/e2e.sh "$group"
}

run_group &
test_pid=$!
result=0
wait "$test_pid" || result=$?
test_pid=
exit "$result"
