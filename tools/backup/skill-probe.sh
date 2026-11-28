skill_probe_name=backup-recovery
skill_probe_root=/workspace/skills

valid_skill_probe_scope() {
  case "$1" in ''|*[!a-zA-Z0-9-]*) return 1 ;; esac
  valid_session_space "$2"
}

valid_skill_probe_revision() {
  case "$1" in ''|*[!a-f0-9]*) return 1 ;; esac
  test "${#1}" -eq 64
}

skill_probe_revision() (
  case "$1" in
    '{"change":{'*'"applied":true'*) ;;
    *) echo 'backup skill probe change did not apply' >&2; exit 1 ;;
  esac
  revision=$(printf '%s\n' "$1" | sed -n 's/.*"revision":"\([a-f0-9]\{64\}\)".*/\1/p')
  if ! valid_skill_probe_revision "$revision"; then
    echo 'backup skill probe returned an invalid revision' >&2; exit 1
  fi
  printf '%s\n' "$revision"
)

seed_skill_probe() (
  owner=$1
  space=$2
  if ! valid_skill_probe_scope "$owner" "$space"; then
    echo 'invalid skill probe scope' >&2; exit 1
  fi
  payload=$(printf '{"edit":{"action":"create","name":"%s","content":"---\\nname: %s\\ndescription: Backup recovery probe\\n---\\n# Backup recovery %s\\n"},"key":"backup-skill/%s"}' \
    "$skill_probe_name" "$skill_probe_name" "$owner" "$owner")
  result=$(printf '%s\n' "$payload" | source_hubctl skills "$owner" "$space" workspace)
  skill_probe_revision "$result"
)

verify_skill_probe() (
  revision=$(cat "$1")
  owner=$2
  space=$3
  runtime=$4
  if ! valid_skill_probe_scope "$owner" "$space" || ! valid_skill_probe_revision "$revision"; then
    echo 'restore drill: invalid backup skill probe scope or revision' >&2; exit 1
  fi
  payload=$(printf '{"edit":{"action":"export","name":"%s"},"key":"restore-skill/%s"}' "$skill_probe_name" "$owner")
  result=$(printf '%s\n' "$payload" | restore_hubctl skills "$owner" "$space" workspace)
  selected=$(skill_probe_revision "$result")
  mount_mode=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/workspace/skills"}}{{.RW}}{{end}}{{end}}' "$runtime")
  if test "$selected" != "$revision" || test "$mount_mode" != false; then
    echo 'restore drill: selected backup skill differs or is writable' >&2; exit 1
  fi
  docker exec "$runtime" sh -ec '
    test "$(cat "$1/.hhub-revision")" = "$2"
    grep -Fxq "$3" "$1/SKILL.md"
  ' sh "$skill_probe_root/$skill_probe_name" "$revision" "# Backup recovery $owner"
  echo 'restore drill: tool-hub selected the saved skill revision and runtime mounted it read-only'
)
