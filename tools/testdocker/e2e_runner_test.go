package testdocker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2ERunnerReusesStackAndRemovesFailedFixture(t *testing.T) {
	t.Parallel()
	runner, err := filepath.Abs("../ci/e2e-runner.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ group, want string }{
		{"public-form", "public-form\n"},
		{"keyring-sources", "keyring-sources: fixture removed\n"},
	} {
		t.Run(tc.group, func(t *testing.T) {
			t.Parallel()
			root := e2eRunnerFixture(t)
			cmd := exec.CommandContext(t.Context(), "sh", runner, tc.group)
			cmd.Dir = root
			cmd.Env = []string{"PATH=" + root + ":/usr/bin:/bin", "HOSTNAME=runner", "HHUB_PROJECT=test-project"}
			out, err := cmd.CombinedOutput()
			if (err != nil) != (tc.group == "keyring-sources") || !strings.Contains(string(out), tc.want) {
				t.Fatalf("runner: %v\n%s", err, out)
			}
		})
	}
}

func e2eRunnerFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tools/ci"), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"docker":          dockerE2EFixture,
		"tools/ci/e2e.sh": "if [ \"$1\" = keyring-sources ]; then test -f fixture; exit 7; fi; printf '%s\\n' \"$1\"\n",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const dockerE2EFixture = `#!/bin/sh
set -eu
case "$1" in
ps) case "$*" in
    *org.hhub.test-runner=runner*) test -f fixture && printf 'fixture-id\n' ;;
    *) printf 'existing-stack-service\n' ;;
    esac ;;
inspect) case "$*" in
    */run/hhub-keyring*) printf 'anonymous-volume\n' ;;
    *) printf 'bind\n' ;;
    esac ;;
cp) : ;;
run) case "$*" in
    *hhub-keyring:local*) touch fixture ;;
    *) exit 2 ;;
    esac ;;
logs) : ;;
rm) rm fixture; printf 'keyring-sources: fixture removed\n' >&2 ;;
*) echo "unexpected docker request: $*" >&2; exit 2 ;;
esac
`
