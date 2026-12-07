#!/bin/sh
set -eu

scratch=$(mktemp -d)
trap 'rm -r "$scratch"' EXIT
ln -s /bin/true "$scratch/find"
cat > "$scratch/docker" <<'EOF'
#!/bin/sh
set -eu
case "$*" in
    *hhub.managed=true*) ;;
    ps*) echo test-postgres ;;
    *Config.Image*) echo postgres@sha256:reviewed ;;
    *com.docker.compose.service*) echo postgres ;;
    image*postgres@sha256:reviewed) echo "${REVIEWED_IMAGE_ID:-running}" ;;
    image*hhub-postgres:local) echo unrelated ;;
    *State.Status*) echo running ;;
    *State.Health*) echo healthy ;;
    *State.ExitCode*) echo 0 ;;
    *.Image*) echo running ;;
    *.Name*) echo /test-postgres ;;
    *) exit 2 ;;
esac
EOF
chmod +x "$scratch/docker"
export PATH="$scratch:$PATH" HHUB_PROJECT=test HHUB_CONTAINER_PREFIX=test-
sh tools/ci/stand-reset.sh
if REVIEWED_IMAGE_ID=rebuilt sh tools/ci/stand-reset.sh > "$scratch/result" 2>&1; then
    exit 1
fi
grep -q 'STALE /test-postgres (postgres@sha256:reviewed)' "$scratch/result"
