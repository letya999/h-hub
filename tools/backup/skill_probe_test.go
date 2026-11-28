package backup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const restoredSkillProbeFixture = `
. ./sessions.sh
. ./skill-probe.sh
fixtures=$1
selected=$2
mount_mode=$3
skill_probe_root="$fixtures/mounted"

restore_hubctl() {
  test "$*" = 'skills backup-probe-user space-1 workspace'
  payload=$(cat)
  case "$payload" in *'"action":"export","name":"backup-recovery"'*) ;; *) return 1 ;; esac
  printf '{"change":{"revision":"%s","approval":false,"applied":true}}\n' "$selected"
}
docker() {
  case "$1" in
    inspect) printf '%s\n' "$mount_mode" ;;
    exec)
      test "$2" = 'restored-container'
      shift 2
      "$@"
      ;;
    *) return 1 ;;
  esac
}
verify_skill_probe "$fixtures/skill-probe" backup-probe-user space-1 restored-container
`

func TestSkillRestoreProbeRequiresSelectedReadOnlyRevision(t *testing.T) {
	t.Parallel()
	revision := strings.Repeat("a", 64)
	changed := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name, selected, mounted, mode string
		success                       bool
	}{
		{"matching", revision, revision, "false", true},
		{"changed-selection", changed, revision, "false", false},
		{"different-mount", revision, changed, "false", false},
		{"writable-mount", revision, revision, "true", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := makeRestoreSkillProbeFixture(t, revision, tc.mounted)
			cmd := exec.CommandContext(t.Context(), "sh", "-ec", restoredSkillProbeFixture, "sh", fixture, tc.selected, tc.mode)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.success {
				t.Fatalf("probe returned %v, output %q", err, out)
			}
		})
	}
}

func makeRestoreSkillProbeFixture(t *testing.T, revision, mounted string) string {
	t.Helper()
	root := t.TempDir()
	tree := filepath.Join(root, "mounted", "backup-recovery")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	for dst, content := range map[string]string{
		filepath.Join(root, "skill-probe"):    revision + "\n",
		filepath.Join(tree, ".hhub-revision"): mounted,
		filepath.Join(tree, "SKILL.md"):       "# Backup recovery backup-probe-user\n",
	} {
		if err := os.WriteFile(dst, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
