# Linux tooling runs in the pinned hhub-dev image.
set windows-shell := ["pwsh.exe", "-NoProfile", "-Command"]

export HHUB_PROJECT := env_var_or_default("HHUB_PROJECT", "hhub")
export HHUB_CONTAINER_PREFIX := if HHUB_PROJECT == "hhub" { "" } else { HHUB_PROJECT + "-" }
export SQLCIPHER_BASE := trim(read("deploy/sqlcipher-base.ref"))
export HERMES_BASE := trim(read("deploy/hermes-image.ref"))
img := env_var_or_default("HHUB_DEV_IMAGE", "hhub-dev@" + trim(read("deploy/dev-image.ref")))
src := justfile_directory()
data := src + "/../" + HHUB_PROJECT + "-data"
recovery := env_var_or_default("HHUB_RECOVERY_DIR", data + "/recovery")
recovery_tmpfs := "--tmpfs /recovery:rw,noexec,nosuid,nodev,size=" + env_var_or_default("HHUB_RECOVERY_TMPFS_SIZE", "1g")
export HHUB_DATA_DIR := data
gocache := env_var_or_default("HHUB_GO_CACHE", HHUB_PROJECT + "-gocache")
rootcache := env_var_or_default("HHUB_ROOT_CACHE", HHUB_PROJECT + "-cache")
run := "docker run --init --rm -v " + src + ":/src:ro -v " + gocache + ":/go -v " + rootcache + ":/root/.cache "
compose := "docker compose -f deploy/compose.yaml"
confvol := HHUB_PROJECT + "-conf"
dsn := "postgres://postgres@postgres:5432/postgres?sslmode=disable"
hubctl := "docker run --rm -i --network " + HHUB_PROJECT + " -e HHUB_ADMIN_DSN=" + dsn + " -e HHUB_CONFIG_DIR=/etc/hhub -e HHUB_DESCRIPTOR=/src/deploy/descriptor.yaml -e HHUB_KEK_DIR=/run/hhub-secrets -v " + confvol + ":/etc/hhub -v " + src + ":/src:ro -v " + data + "/secrets:/run/hhub-secrets hhub-hubctl:local"
testdock := "-e HHUB_TEST_DOCKER_SOCK=/run/hhub-test-docker/docker.sock -v " + HHUB_PROJECT + "_test-docker-sock:/run/hhub-test-docker "
e2erun := run + "--network " + HHUB_PROJECT + " -e HHUB_PROJECT -e HHUB_CONTAINER_PREFIX -v /var/run/docker.sock:/var/run/docker.sock -e HHUB_ADMIN_DSN=" + dsn + " -e HHUB_TEST_DSN=" + dsn + " -v " + confvol + ":/etc/hhub:ro -v " + data + "/secrets:/run/hhub-secrets:ro -v hhub_" + HHUB_PROJECT + "-space-worker-sockets:/run/hhub-worker-slots -v " + HHUB_PROJECT + "_local-mcp-sockets:/run/hhub-local-mcp " + testdock
dbcompose := "docker compose -p " + HHUB_PROJECT + "-fast -f deploy/test-db.yaml"

fast: db
    {{ run }}--network {{ HHUB_PROJECT }}-fast_default -e HHUB_TEST_DSN={{ dsn }} {{ img }} sh -ec 'golangci-lint run --build-tags libsqlite3 ./... & lint=$!; result=0; sh tools/ci/check.sh fast || result=$?; wait "$lint" || result=$?; exit "$result"'

db:
    {{ dbcompose }} up -d --wait postgres

gates:
    {{ run }}{{ img }} sh tools/ci/check.sh hooks

check-commit:
    {{ run }}-e HHUB_COMMIT_MSG_FILE {{ img }} sh -ec 'go test ./tools/gates -run "^TestFixNeedsTestCommit$" -count=1 -args -commit-msg "$HHUB_COMMIT_MSG_FILE"'

images:
    docker buildx bake --load
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock {{ img }} sh tools/hermes/verify-pin.sh

# Reuse the current images. Init is idempotent and does not run transfers.
up:
    {{ compose }} up -d --wait postgres
    {{ compose }} --profile install run --rm --no-deps init
    {{ compose }} up -d --wait

down:
    {{ compose }} --profile test down

_test-stack:
    {{ compose }} up -d --wait postgres
    {{ compose }} --profile install run --rm --no-deps init
    {{ compose }} -f deploy/compose-test.yaml --profile test up -d --wait
    {{ run }}-e HHUB_PROJECT -v /var/run/docker.sock:/var/run/docker.sock -v {{ HHUB_PROJECT }}_test-docker-sock:/run/test-docker {{ img }} sh tools/testdocker/load-image.sh
    docker run --rm --entrypoint sh -v {{ gocache }}:/go hhub-hubctl:local -ec 'mkdir -p /go/bin; cp /usr/local/bin/hubctl /go/bin/hubctl'

e2e group: _test-stack
    {{ e2erun }}{{ if group == "keyring-sources" { "-v " + HHUB_PROJECT + "_keyring-proof:/run/hhub-keyring " } else if group == "keyring-restore" { "-e HHUB_RESTORE_SUBNET " } else { "" } }}{{ img }} sh tools/ci/e2e.sh {{ group }}

load: (e2e "load")

# Build one output and place it on the last baked image.
dev svc:
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock -v {{ data }}:/state {{ img }} sh tools/ci/dev-overlay.sh {{ svc }} {{ HHUB_PROJECT }}
    {{ compose }} -f {{ data }}/dev-compose.yaml up -d --no-deps --force-recreate {{ svc }}

# capture all databases, installation config and host KEK outside git
backup mode="plain":
    docker run --rm --network {{ HHUB_PROJECT }} -e HHUB_PROJECT {{ recovery_tmpfs }} -v /var/run/docker.sock:/var/run/docker.sock \
      -v {{ src }}:/src:ro -v {{ data }}/backups:/backup \
      -v {{ data }}/secrets:/run/hhub-secrets:ro -v {{ confvol }}:/etc/hhub:ro \
      --mount "type=bind,source={{ recovery }}/recipient,target=/run/hhub-recovery/recipient,readonly" \
      -v {{ gocache }}:/go -v {{ rootcache }}:/root/.cache \
      {{ img }} sh /src/tools/backup/backup.sh {{ mode }}

# Run after fencing writes on the source installation.
recovery-evidence point="latest":
    {{ run }}--network none {{ recovery_tmpfs }} -e HHUB_PROJECT -v /var/run/docker.sock:/var/run/docker.sock \
      -v {{ data }}/backups:/backup:ro -v "{{ recovery }}:/run/hhub-recovery" \
      {{ img }} sh /src/tools/backup/recovery-evidence.sh {{ point }}

# restore the latest backup into fresh, isolated Docker resources
restore-drill point="latest":
    docker run --rm --network none -e HHUB_PROJECT -e HHUB_RESTORE_SUBNET {{ recovery_tmpfs }} -v /var/run/docker.sock:/var/run/docker.sock \
      -v {{ src }}:/src:ro -v {{ data }}/backups:/backup:ro \
      -v "{{ recovery }}:/run/hhub-recovery:ro" \
      -v {{ gocache }}:/go -v {{ rootcache }}:/root/.cache \
      {{ img }} sh /src/tools/backup/restore-drill.sh {{ point }}

# Move the workspace while its runtime, worker and service writers are stopped.
workspace-transfer mode:
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock \
      {{ img }} sh /src/tools/upgrade/workspace-transfer.sh {{ mode }}

# Separate derived skill projections before transferring workspace ownership.
skill-projections-transfer:
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock \
      {{ img }} sh /src/tools/upgrade/skill-projections-transfer.sh

# Switch registry ownership with both database writers stopped.
skill-cutover:
    {{ run }}--network {{ HHUB_PROJECT }} -e HHUB_ADMIN_DSN={{ dsn }} {{ img }} go run ./tools/skill-transfer cutover

# Move saved channel bindings after starting the new task-engine and stopping channel-hub.
conversation-transfer:
    {{ run }}-e HHUB_PROJECT -v /var/run/docker.sock:/var/run/docker.sock {{ img }} sh tools/upgrade/conversation-transfer.sh

# live-install upgrade: drain runtimes, activate new images, smoke,
# roll back to the previous pins on failure
upgrade:
    sh tools/upgrade/upgrade.sh

# --- real provider path (manual only; checks and CI never reach it) ---

# materialize the cliproxy client key + config into the two volumes
cliproxy-init:
    sh tools/cliproxy/init.sh

# OAuth sign-in for the Devin account (interactive, on the host)
models-login:
    sh tools/cliproxy/login.sh

# start the pinned cliproxy upstream on the egress-only network
cliproxy-up:
    sh tools/cliproxy/up.sh

# start the same pinned component with a deterministic throwaway config
cliproxy-test-up:
    sh tools/cliproxy/test-up.sh

# one real conversation through hubctl chat on the devin route
chat-real user='manual' msg='say hello in one short sentence':
    sh tools/cliproxy/chat-real.sh {{ user }} "{{ msg }}"

init:
    {{ hubctl }} init

doctor:
    {{ hubctl }} doctor

# write an installation secret into the broker; value on stdin or --from-file
secret-set name *args:
    {{ hubctl }} secret set {{ name }} {{ args }}

# docker disk budget of the dev machine (tools/, not a second gate set)
devenv:
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock {{ img }} go run ./tools/devenv
