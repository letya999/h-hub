# just check: same gate set locally and in CI (rule 23).
# On Windows this file only launches the pinned hhub-dev container
# (pwsh, never Git Bash); inside Linux it runs the gates directly.
set windows-shell := ["pwsh.exe", "-NoProfile", "-Command"]

img      := "hhub-dev@" + `cat deploy/dev-image.ref`
sqlciph  := `cat deploy/sqlcipher-base.ref`
src      := justfile_directory()
data     := src + "/../h-hub-data"
gocache  := env_var_or_default("HHUB_GO_CACHE", "hhub-gocache")
rootcache := env_var_or_default("HHUB_ROOT_CACHE", "hhub-cache")
cachevols := "-v " + gocache + ":/go -v " + rootcache + ":/root/.cache "
run      := "docker run --rm -v " + src + ":/src:ro " + cachevols
runnet   := "docker run --rm --network hhub -e HHUB_TEST_DSN=" + dsn + \
            " -v " + src + ":/src:ro " + cachevols
confvol  := "hhub-conf"
dsn      := "postgres://postgres@postgres:5432/postgres?sslmode=disable"
hubctl   := "docker run --rm -i --network hhub -e HHUB_ADMIN_DSN=" + dsn + \
            " -e HHUB_CONFIG_DIR=/etc/hhub -e HHUB_DESCRIPTOR=/src/deploy/descriptor.yaml -e HHUB_KEK_DIR=/run/hhub-secrets" + \
            " -v " + confvol + ":/etc/hhub -v " + src + ":/src:ro -v " + data + "/secrets:/run/hhub-secrets hhub-hubctl:local"

testdock := "-e HHUB_TEST_DOCKER_SOCK=/run/hhub-test-docker/docker.sock " + \
            "-v hhub_test-docker-sock:/run/hhub-test-docker "
checkrun := "docker run --rm --network hhub -v /var/run/docker.sock:/var/run/docker.sock " + \
            "-e HHUB_TEST_DSN=" + dsn + " -e HHUB_ADMIN_DSN=" + dsn + \
            " -v hhub-conf:/etc/hhub:ro -v " + data + "/secrets:/run/hhub-secrets:ro" + \
            " -v hhub_hhub-space-worker-sockets:/run/hhub-worker-slots:ro" + \
            " -v " + src + ":/src:ro " + cachevols + testdock
check_line := if os() == "windows" { "just stack-test && " + checkrun + img + " just _check" } else { "just _check" }
fast_line  := if os() == "windows" { run + img + " just check-fast" } else { "just _check-fast" }
commit_line := if os() == "windows" { run + "-e HHUB_COMMIT_MSG_FILE " + img + " just _check-commit" } else { "just _check-commit" }

# every gate, same locally and in CI
check:
    {{ check_line }}

# the full gate inside the pinned container from any docker host;
# CI runs this so the container invocation lives in exactly one place
check-container:
    {{ checkrun }}{{ img }} just _check

# fast part for pre-commit
check-fast:
    {{ fast_line }}

# rule-21 gate for .githooks/commit-msg: the commit being created
check-commit:
    {{ commit_line }}

# build the pinned dev image and record its digest
dev-image:
    docker build -f deploy/dev.Dockerfile --build-arg SQLCIPHER_BASE={{ sqlciph }} -t hhub-dev:build .
    docker images -q --no-trunc hhub-dev:build > deploy/dev-image.ref
    docker tag hhub-dev:build hhub-dev:0.0.1

# --- inner recipes, executed inside the container (Linux) ---

_check:
    go build -tags libsqlite3 ./...
    golangci-lint run --build-tags libsqlite3 ./...
    go vet -tags "hhube2e hhubdb libsqlite3" ./...
    sh /src/tools/tracecheck/run.sh
    gitleaks git .
    go run ./tools/descriptor check

_check-fast:
    golangci-lint run ./...
    go test $(go list ./... | grep -v /tools/proof)
    gitleaks protect --staged

_check-commit:
    go test ./tools/gates -run '^TestFixNeedsTestCommit$' -count=1 -args -commit-msg "$HHUB_COMMIT_MSG_FILE"

# --- stack operations (host side, docker commands work in both shells) ---

# verify and fetch the official Hermes release before building the stack
hermes-image:
    docker run --rm -v {{ src }}:/src:ro -v /var/run/docker.sock:/var/run/docker.sock {{ trim(read("deploy/dev-image.ref")) }} sh tools/hermes/verify-pin.sh

# build every service/runtime/test image the stack needs
images: hermes-image
    docker build -f deploy/hubctl.Dockerfile -t hhub-hubctl:local .
    docker build -f deploy/svc.Dockerfile --build-arg SVC=identity-hub -t hhub-identity-hub:local .
    docker build -f deploy/svc.Dockerfile --build-arg SVC=channel-hub -t hhub-channel-hub:local .
    docker build -f deploy/svc.Dockerfile --build-arg SVC=task-engine -t hhub-task-engine:local .
    docker build -f deploy/svc.Dockerfile --build-arg SVC=spawn-controller -t hhub-spawn-controller:local .
    docker build -f deploy/terminal-worker.Dockerfile -t hhub-terminal-worker:local .
    docker build -f deploy/svc.Dockerfile --build-arg SVC=harness-runtime -t hhub-harness-runtime:local .
    docker build -f deploy/svc.Dockerfile --build-arg SVC=model-gateway -t hhub-model-gateway:local .
    docker build -f deploy/svc.Dockerfile --build-arg SVC=tool-hub -t hhub-tool-hub:local .
    docker build -f deploy/broker.Dockerfile --build-arg SQLCIPHER_BASE={{ sqlciph }} -t hhub-credential-broker:local .
    docker build -f test/scripted-model/Dockerfile -t hhub-scripted-model:local .
    # Superseded :local builds go dangling on every rebuild; reclaim them.
    # Only dangling (untagged, unreferenced) layers go — tagged and pinned
    # images of any project stay.
    docker image prune -f

# bring the product stack up: postgres -> init -> services. Idempotent.
# Test infrastructure stays behind the compose `test` profile.
stack: images
    docker compose -f deploy/compose.yaml up -d --wait postgres
    just init
    {{ run }}--network hhub -e HHUB_ADMIN_DSN={{ dsn }} {{ img }} go run ./tools/skill-transfer bootstrap
    docker compose -f deploy/compose.yaml up -d --wait
    # Reload the approved local executor image when only that image changed.
    docker compose -f deploy/compose.yaml up -d --wait --no-deps --force-recreate spawn-controller

# add the deterministic model and the isolated container-engine fixture
stack-test: stack
    docker compose -f deploy/compose.yaml run --rm --no-deps -v {{ src }}/test/fixtures/worker-recipes.yaml:/recipes.yaml:ro keydist --conf /conf --keys /keys --descriptor /descriptor.yaml --worker-recipes /recipes.yaml
    docker compose -f deploy/compose.yaml up -d --wait --no-deps --force-recreate spawn-controller tool-hub
    -docker rm -f scripted-model
    docker compose -f deploy/compose.yaml --profile test up -d --wait scripted-model test-dockerd
    sh tools/testdocker/load-image.sh

# run the acceptance suite against the live test stack
e2e: stack-test
    docker run --rm --network hhub \
      -v /var/run/docker.sock:/var/run/docker.sock \
      -e HHUB_ADMIN_DSN={{ dsn }} \
      -e HHUB_TEST_DOCKER_SOCK=/run/hhub-test-docker/docker.sock \
      -v hhub_test-docker-sock:/run/hhub-test-docker \
      -v hhub-conf:/etc/hhub:ro \
      -v hhub_hhub-space-worker-sockets:/run/hhub-worker-slots:ro \
      -v {{ data }}/secrets:/run/hhub-secrets:ro \
      -v {{ src }}:/src:ro -v {{ gocache }}:/go -v {{ rootcache }}:/root/.cache \
      {{ img }} sh /src/tools/tracecheck/e2e.sh

# optional three-user load measurement, separate from mandatory e2e
load: stack-test
    docker run --rm --network hhub \
      -e HHUB_ADMIN_DSN={{ dsn }} \
      -v hhub-conf:/etc/hhub:ro \
      -v {{ src }}:/src:ro -v {{ gocache }}:/go -v {{ rootcache }}:/root/.cache \
      {{ img }} go test -tags hhube2e,hhubload -run '^TestThreeUserLoad$' -v -count=1 -timeout 10m ./test/e2e/channel

# capture all databases, installation config and host KEK outside git
backup mode="plain":
    docker run --rm --network hhub -v /var/run/docker.sock:/var/run/docker.sock \
      -v {{ src }}:/src:ro -v {{ data }}/backups:/backup \
      -v {{ data }}/secrets:/run/hhub-secrets:ro -v hhub-conf:/etc/hhub:ro \
      -v {{ gocache }}:/go -v {{ rootcache }}:/root/.cache \
      {{ img }} sh /src/tools/backup/backup.sh {{ mode }}

# restore the latest backup into fresh, isolated Docker resources
restore-drill:
    docker run --rm --network none -v /var/run/docker.sock:/var/run/docker.sock \
      -v {{ src }}:/src:ro -v {{ data }}/backups:/backup:ro \
      -v {{ gocache }}:/go -v {{ rootcache }}:/root/.cache \
      {{ img }} sh /src/tools/backup/restore-drill.sh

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
    {{ run }}--network hhub -e HHUB_ADMIN_DSN={{ dsn }} {{ img }} go run ./tools/skill-transfer cutover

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

# locally smoke the frozen 0.0.4 identity image on the restored 0.0.5 backup
nminus1-smoke:
    docker run --rm -v /var/run/docker.sock:/var/run/docker.sock \
      -e GHCR_TOKEN \
      -v {{ src }}:/src:ro -v {{ data }}/backups:/backup:ro \
      -v {{ gocache }}:/go -v {{ rootcache }}:/root/.cache \
      {{ img }} sh /src/tools/backup/nminus1-smoke.sh

# start postgres from the generated compose
up:
    docker compose -f deploy/compose.yaml up -d

down:
    docker compose -f deploy/compose.yaml down

# build hubctl into the go cache volume
hubctl-build:
    {{ run }}{{ img }} go build -o /go/bin/hubctl ./cmd/hubctl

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
