# Linux tooling runs in the pinned hhub-dev image.
set windows-shell := ["pwsh.exe", "-NoProfile", "-Command"]

export HHUB_PROJECT := env_var_or_default("HHUB_PROJECT", "hhub")
export HHUB_CONTAINER_PREFIX := if HHUB_PROJECT == "hhub" { "" } else { HHUB_PROJECT + "-" }
export SQLCIPHER_BASE := trim(read("deploy/sqlcipher-base.ref"))
export HERMES_BASE := trim(read("deploy/hermes-image.ref"))
export CLIPROXY_IMAGE := trim(read("deploy/cliproxy-image.ref"))
export IMAGE_PREFIX := "hhub-"
export IMAGE_TAG := "local"
img := env_var_or_default("HHUB_DEV_IMAGE", "hhub-dev@" + trim(read("deploy/dev-image.ref")))
src := justfile_directory()
data := src + "/../" + HHUB_PROJECT + "-data"
recovery := env_var_or_default("HHUB_RECOVERY_DIR", data + "/recovery")
recovery_tmpfs := "--tmpfs /recovery:rw,noexec,nosuid,nodev,size=" + env_var_or_default("HHUB_RECOVERY_TMPFS_SIZE", "1g")
export HHUB_DATA_DIR := data
gocache := env_var_or_default("HHUB_GO_CACHE", "hhub-gocache")
rootcache := env_var_or_default("HHUB_ROOT_CACHE", "hhub-cache")
run := "docker run --init --rm --pull never -v " + src + ":/src:ro -v " + gocache + ":/go -v " + rootcache + ":/root/.cache "
cliproxy_overlay := ".local/cliproxy-" + HHUB_PROJECT + ".yaml"
compose := "docker compose -f deploy/compose.yaml" + if path_exists(cliproxy_overlay) == "true" { " -f " + quote(cliproxy_overlay) + " --profile cliproxy" } else { "" }
runtime_image := env_var_or_default("HHUB_RUNTIME_IMAGE", "hhub-harness-runtime:" + env_var_or_default("HHUB_IMAGE_TAG", "local"))
confvol := HHUB_PROJECT + "-conf"
dsn := "postgres://postgres@postgres:5432/postgres?sslmode=disable"
hubctl := "docker run --rm -i --network " + HHUB_PROJECT + " -e HHUB_ADMIN_DSN=" + dsn + " -e HHUB_CONFIG_DIR=/etc/hhub -e HHUB_DESCRIPTOR=/src/deploy/descriptor.yaml -e HHUB_KEK_DIR=/run/hhub-secrets -v " + confvol + ":/etc/hhub -v " + src + ":/src:ro -v " + data + "/secrets:/run/hhub-secrets hhub-hubctl:local"
e2evols := confvol + " hhub_" + HHUB_PROJECT + "-space-worker-sockets " + HHUB_PROJECT + "_local-mcp-sockets"
fixturealiases := "--network-alias git-http-proof.mcp.hhub.invalid --network-alias recipe-evidence-proof.mcp.hhub.invalid "
e2erun := "--network " + HHUB_PROJECT + " " + fixturealiases + "-e HHUB_ADMIN_DSN=" + dsn + " -e HHUB_TEST_DSN=" + dsn + " -v " + confvol + ":/etc/hhub:ro -v " + data + "/secrets:/run/hhub-secrets:ro -v hhub_" + HHUB_PROJECT + "-space-worker-sockets:/run/hhub-worker-slots -v " + HHUB_PROJECT + "_local-mcp-sockets:/run/hhub-local-mcp "
dbcompose := "docker compose -p hhub-fast -f deploy/test-db.yaml"

fast: _hooks-path _disk-room db
    {{ run }}--network hhub-fast_default -e HHUB_TEST_DSN={{ dsn }} {{ img }} sh -ec 'golangci-lint run --build-tags libsqlite3 ./... & lint=$!; result=0; sh tools/ci/check.sh fast || result=$?; wait "$lint" || result=$?; exit "$result"'

db:
    {{ dbcompose }} up -d --wait postgres

_hooks-path:
    @sh -ec 'test "$(git config --get core.hooksPath)" = .githooks || { echo "Run git config --local core.hooksPath .githooks" >&2; exit 1; }'

commit-gate:
    sh tools/ci/commit-gate.sh

_commit-snapshot:
    {{ run }}{{ img }} sh -ec 'snapshot=$(mktemp -d); cp -a /src/. "$snapshot"; cd "$snapshot"; exec sh tools/ci/check.sh commit'

check-commit message:
    sh tools/ci/commit-gate.sh {{ quote(message) }}

_commit-message:
    {{ run }}{{ img }} go test ./tools/gates -run '^TestFixNeedsTestCommit$' -count=1 -args -commit-msg .git/COMMIT_EDITMSG

budget:
    {{ run }}{{ img }} go run ./tools/archtest/cmd

[unix]
budget-tighten:
    #!/bin/sh
    set -eu
    patch=$({{ run }}{{ img }} go run ./tools/archtest/cmd -tighten)
    if [ -n "$patch" ]; then printf '%s\n' "$patch" | git apply --unidiff-zero -; fi

[windows]
[script('pwsh.exe', '-NoProfile', '-File')]
[extension('.ps1')]
budget-tighten:
    $patch = {{ run }}{{ img }} go run ./tools/archtest/cmd -tighten
    if ($LASTEXITCODE) { exit $LASTEXITCODE }
    if (!$patch) { exit 0 }
    $file = [IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($file, (($patch -join "`n") + "`n"), [Text.UTF8Encoding]::new($false))
        git apply --unidiff-zero -- $file
        exit $LASTEXITCODE
    } finally {
        Remove-Item -LiteralPath $file
    }

images *targets: devenv
    docker buildx bake --load --set '*.labels.org.hhub.local-build=1' {{ targets }}
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock {{ img }} go run ./tools/devenv prune-images
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock {{ img }} sh tools/hermes/verify-pin.sh

keyring-image: devenv
    docker build -f deploy/keyring.Dockerfile --label org.hhub.local-build=1 -t hhub-keyring:local .
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock {{ img }} go run ./tools/devenv prune-images

# Reuse the current images. Init is idempotent and does not run transfers.
up: _runtime-images
    {{ compose }} up -d --wait postgres
    {{ compose }} --profile install run --rm --no-deps init
    {{ compose }} up -d --wait

_runtime-images: _disk-room
    @docker image inspect --format '{{"{{.Id}}"}}' {{ quote(HERMES_BASE) }} || docker pull {{ quote(HERMES_BASE) }}
    @docker image inspect --format '{{"{{.Id}}"}}' {{ quote(runtime_image) }}{{ if runtime_image == "hhub-harness-runtime:local" { " || just images harness-runtime" } else { "" } }}

down:
    {{ compose }} --profile test down

e2e group: _disk-room
    @{{ if group == "keyring-sources" { "docker image inspect --format '{{.Id}}' hhub-keyring:local" } else { "docker volume inspect --format '{{.Name}}' " + e2evols } }}
    {{ run }}--cpus 4 --memory 6g -e GOMAXPROCS=4 -e HHUB_PROJECT -e HHUB_CONTAINER_PREFIX -e HHUB_RESTORE_SUBNET -v /var/run/docker.sock:/var/run/docker.sock {{ if group == "keyring-sources" { "--network none -v /run/hhub-keyring " } else { e2erun } }}{{ if group == "terminal" { "-v /run/test-docker " } else { "" } }}{{ img }} sh tools/ci/e2e-runner.sh {{ quote(group) }}

e2e-one test: _disk-room
    @docker volume inspect --format '{{"{{.Name}}"}}' {{ e2evols }}
    {{ run }}--cpus 4 --memory 6g -e GOMAXPROCS=4 -e HHUB_PROJECT -e HHUB_CONTAINER_PREFIX -v /var/run/docker.sock:/var/run/docker.sock {{ e2erun }}{{ img }} sh -ec 'case "{{ test }}" in *[!A-Za-z0-9_]*|"") echo "bad test name" >&2; exit 2;; esac; work=$(mktemp -d); kd=$(docker ps -aq --filter label=com.docker.compose.project=${HHUB_PROJECT} --filter label=com.docker.compose.service=keydist); docker cp "$kd:/usr/local/bin/hubctl" "$work/hubctl"; export PATH="$work:$PATH"; go test -tags hhube2e -count=1 -timeout 5m -run "^{{ test }}$" -v ./test/e2e/channel/'

stand-reset: _disk-room
    {{ run }}-e HHUB_PROJECT -e HHUB_CONTAINER_PREFIX -v /var/run/docker.sock:/var/run/docker.sock -v hhub_{{ HHUB_PROJECT }}-space-worker-sockets:/run/hhub-worker-slots -v {{ HHUB_PROJECT }}_local-mcp-sockets:/run/hhub-local-mcp {{ img }} sh tools/ci/stand-reset.sh

load: (e2e "load")

# Reuse the base image and mount the rebuilt executable.
dev svc: _disk-room
    @docker inspect --type container --format '{{"{{.Name}}"}}' {{ quote(HHUB_CONTAINER_PREFIX + svc) }}
    {{ run }}-v {{ data }}:/state {{ img }} sh -ec 'go run ./tools/devenv go-cache; exec sh tools/ci/dev-overlay.sh "$1"' sh {{ quote(svc) }}
    {{ compose }} -f {{ data }}/dev-compose.yaml up -d --no-deps --no-build --pull never --force-recreate {{ quote(svc) }}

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
devenv: _disk-room
    {{ run }}-v /var/run/docker.sock:/var/run/docker.sock {{ img }} go run ./tools/devenv

[windows]
_disk-room:
    @if ((Get-PSDrive -Name ([IO.Path]::GetPathRoot((Get-Location).Path).Substring(0,1))).Free -lt 15GB -or (Get-PSDrive -Name $env:LOCALAPPDATA.Substring(0,1)).Free -lt 15GB) { throw 'Local Docker work requires 15 GiB of free space' }

[unix]
_disk-room:
    @df -Pk . | awk 'END { if ($4 < 15 * 1024 * 1024) { print "Local Docker work requires 15 GiB of free space"; exit 1 } }'
