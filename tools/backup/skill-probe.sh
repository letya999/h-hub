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
  base=$(skill_probe_revision "$result")
  payload=$(printf '{"edit":{"action":"write","name":"%s","base_revision":"%s","path":"scripts/check.py","content":"print(\\"restored skill %s\\")\\n"},"key":"backup-script/%s"}' \
    "$skill_probe_name" "$base" "$owner" "$owner")
  preview=$(printf '%s\n' "$payload" | source_hubctl skills "$owner" "$space" workspace)
  case "$preview" in *'"approval":true'*'"applied":false'*) ;; *) exit 1 ;; esac
  expected=$(printf '%s\n' "$preview" | sed -n 's/.*"revision":"\([a-f0-9]\{64\}\)".*/\1/p')
  valid_skill_probe_revision "$expected"
  result=$(printf '{"revision":"%s",%s\n' "$expected" "${payload#\{}" | source_hubctl skills "$owner" "$space" workspace)
  active=$(skill_probe_revision "$result")
  test "$active" = "$expected"
  printf '%s %s\n' "$active" "$base"
)

verify_skill_probe() (
  read -r revision inactive < "$1"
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
  if test -n "$inactive"; then
    verify_inactive_skill_probe "$inactive" "$owner" "$space" "$runtime"
    run_restored_skill_probe "$revision" "$owner" "$space"
  fi
)

verify_inactive_skill_probe() (
  inactive=$1 owner=$2 space=$3 runtime=$4
  valid_skill_probe_revision "$inactive"
  payload=$(printf '{"edit":{"action":"export","name":"%s","revision":"%s"},"key":"restore-inactive/%s"}' \
    "$skill_probe_name" "$inactive" "$owner")
  result=$(printf '%s\n' "$payload" | restore_hubctl skills "$owner" "$space" workspace)
  actual=$(skill_probe_revision "$result")
  test "$actual" = "$inactive"
  docker exec "$runtime" python3 -c '
import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as archive:
    assert archive.namelist() == ["backup-recovery/SKILL.md"]
    assert sys.argv[2].encode() in archive.read("backup-recovery/SKILL.md").splitlines()
' "/workspace/files/$skill_probe_name-$(printf %.12s "$inactive").zip" "# Backup recovery $owner"
  echo 'restore drill: inactive skill revision exported and its file bytes checked'
)

run_restored_skill_probe() (
  revision=$1 owner=$2 space=$3
  go build -o "$scratch/probe-passport" ./tools/backup/probe-passport
  dev_image="hhub-dev@$(cat /src/deploy/dev-image.ref)"
  docker create --name "$registry_tool" --network "$net" -v "$operator_conf:/etc/hhub:ro" \
    --entrypoint /tmp/probe-passport "$dev_image" "$owner" "$space" >/dev/null
  docker cp "$scratch/probe-passport" "$registry_tool:/tmp/probe-passport"
  docker start -a "$registry_tool"
  test "$(docker inspect -f '{{.State.ExitCode}}' "$registry_tool")" = 0
  docker rm "$registry_tool" >/dev/null

  scenario=restored-skill
  docker run --rm --network "$net" -i "$dev_image" \
    sh -ec 'cat > /tmp/scenario; wget -O- --post-file=/tmp/scenario http://scripted-model:9000/v1/scenarios' <<EOF
id: $scenario
steps:
  - expect: "scenario:$scenario go"
    tool_calls:
      - name: terminal_exec
        arguments: '{"skill":{"name":"$skill_probe_name","revision":"$revision","script":"scripts/check.py"},"timeout_ms":5000}'
  - expect: "scenario:$scenario go"
    expect_tool_result: "restored skill $owner"
    respond: "restored skill executed"
EOF
  answer=$(restore_hubctl chat "$owner" "scenario:$scenario go")
  case "$answer" in
    *"restored skill executed"*) ;;
    *)
      printf 'restore drill: restored skill scenario returned %s\n' "$answer" >&2
      docker exec "$pg" psql -U postgres -d task_engine -Atc \
        "SELECT e.data FROM run_events e JOIN runs r ON r.id=e.run
         JOIN jobs j ON j.id=r.job WHERE j.input='scenario:restored-skill go' AND e.kind='final-fail'" >&2
      exit 1
      ;;
  esac
  echo 'restore drill: active skill executed in a real worker via the mock channel and scripted model'
)
