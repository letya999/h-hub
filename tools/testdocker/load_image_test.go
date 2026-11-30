package testdocker

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLoadWorkerImageWithoutWritableDataDirectory(t *testing.T) {
	t.Parallel()
	root := workerImageFixture(t)
	script, err := filepath.Abs("load-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", script)
	cmd.Dir = filepath.Join(root, "repo")
	cmd.Env = []string{"PATH=" + root + ":/usr/bin:/bin", "TMPDIR=" + root}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("load worker image: %v\n%s", err, output)
	}
}

func workerImageFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "deploy"), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"docker":                    dockerImageFixture,
		"h-hub-data":                "unavailable to this user",
		"repo/deploy/dev-image.ref": "sha256:test\n",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const dockerImageFixture = `#!/bin/sh
set -eu
case "$1" in
image) printf 'source-image\n' ;;
save)
	if [ "$2" = "-o" ]; then
		printf 'archive bytes\n' > "$3"
	else
		printf 'archive bytes\n'
	fi
	;;
-H)
	case "$3" in
	image) exit 1 ;;
	load) test "$4" = "-i"; test "$(cat "$5")" = 'archive bytes' ;;
	*) exit 2 ;;
	esac
	;;
*) exit 2 ;;
esac
`
