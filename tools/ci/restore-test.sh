#!/bin/sh
set -eu

script=$(cd "$(dirname "$0")" && pwd)/restore.sh
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
mkdir "$scratch/bin" "$scratch/src"
: > "$scratch/h-hub-data"
cat > "$scratch/bin/docker" <<'EOF'
#!/bin/sh
case "$*" in
  'volume create') echo ci-backup ;;
  'volume rm ci-backup') echo cleanup >&2 ;;
  *'go run ./tools/recovery keygen '*) ;;
  *'cat hhub-hubctl:local /etc/hhub/keys/operator.pub') echo fixture ;;
  *' -v ci-backup:/backup '*'/backup.sh with-session')
    if [ "$BACKUP_CASE" = 'backup failure' ]; then exit 23; fi
    ;;
  *' -v ci-backup:/backup:ro '*'/restore-drill.sh') echo restore ;;
  *) printf 'unexpected docker invocation: %s\n' "$*" >&2; exit 99 ;;
esac
EOF
chmod +x "$scratch/bin/docker"
export PATH="$scratch/bin:$PATH"
cd "$scratch/src"

BACKUP_CASE=success sh "$script" > "$scratch/events" 2>&1
test "$(cat "$scratch/events")" = 'restore
cleanup'

status=0
BACKUP_CASE='backup failure' sh "$script" > "$scratch/events" 2>&1 || status=$?
test "$status" -eq 23
test "$(cat "$scratch/events")" = cleanup

. "$(dirname "$script")/../backup/sessions.sh"
probe_hubctl() {
    case "$*" in
        'chat probe remember marker')
            printf 'sent\n' >> "$scratch/probe-events"
            echo 'Working'
            ;;
        'chat read probe') echo 'answer: remember marker' ;;
        *) return 1 ;;
    esac
}
expect_session_reply probe_hubctl probe 'answer: remember marker' 'remember marker'
test "$(cat "$scratch/probe-events")" = sent
