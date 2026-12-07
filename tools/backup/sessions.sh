# Run the same SQLite library as the pinned Hermes runtime.
session_archive() (
  mode=$1
  volume=$2
  access=rw
  if test "$mode" = capture; then access=ro; fi
  docker run --rm -i --network none --read-only --cap-drop ALL \
    --security-opt no-new-privileges --user 65534:65534 -v /tmp \
    -v "$volume:/var/tmp:$access" --entrypoint /opt/hermes/.venv/bin/python \
    "$(cat /src/deploy/hermes-image.ref)" -c "$(cat /src/tools/backup/session-archive.py)" "$mode"
)

valid_session_space() {
  case "$1" in
    *[!a-zA-Z0-9-]* | space-) return 1 ;;
    space-*) return 0 ;;
    *) return 1 ;;
  esac
}

# The chat client returns after a quiet period. A rehearsal needs its expected answer.
expect_session_reply() (
  hubctl=$1
  external=$2
  expected=$3
  deadline=$(($(date +%s) + 150))
  answer=$("$hubctl" chat "$external" "$4") || exit "$?"
  while :; do
    case "$answer" in *"$expected"*) exit 0 ;; esac
    if test "$(date +%s)" -ge "$deadline"; then
      printf 'session probe %s did not return %s\n' "$external" "$expected" >&2
      exit 1
    fi
    sleep 1
    answer=$("$hubctl" chat read "$external") || exit "$?"
  done
)
