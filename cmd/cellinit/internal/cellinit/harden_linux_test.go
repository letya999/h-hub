//go:build linux

package cellinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "shim" {
		code, err := execHardened(os.Args[2:], func() (hardeningPolicy, error) {
			return hardeningPolicy{RW: []string{"/tmp"}}, nil
		})
		fmt.Fprintln(os.Stderr, "shim:", err)
		os.Exit(code)
	}
	if len(os.Args) == 3 && os.Args[1] == "inspect-cli" {
		if err := inspectCLIProcess(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print("checked child credential transport")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSkillChildKeepsScopedCredentialAndWorkingDirectory(t *testing.T) {
	t.Parallel()
	// Use a tmpfs outside the policy's allowed paths, as in the worker.
	private := privateFixture(t)
	req := wv1.ExecReq{Argv: []string{"/bin/sh", "-ec", `
		test "$(cat marker)" = 'in working directory'
		test "$(cat "$FIXTURE_FILE")" = 'fixture-value'
		test ! -e /proc/self/fd/4
		if cat "$1" >/dev/null 2>&1; then exit 1; fi
	`, "test-skill", private.Name()}, Credentials: wv1.SkillCredentials{Fields: map[string]string{"FIXTURE": "fixture-value"}}}
	cmd := skillCommand(t.Context(), req, openFixtureWorkdir(t))
	if err := passSkillCredentials(cmd, req.Credentials, "/dev/shm"); err != nil {
		t.Fatal(err)
	}
	credential := cmd.ExtraFiles[0]
	t.Cleanup(func() {
		if err := credential.Close(); err != nil {
			t.Error(err)
		}
	})
	cmd.ExtraFiles = append(cmd.ExtraFiles, private)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hardened skill command: %v\n%s", err, out)
	}
}

func TestTerminalSessionUsesChildIsolation(t *testing.T) {
	t.Parallel()
	private := privateFixture(t)
	req := wv1.ExecReq{Argv: []string{"/bin/sh", "-ec", `
		if cat "$1" >/dev/null 2>&1; then exit 1; fi
		printf 'terminal ready'
	`, "test-terminal", private.Name()}, TimeoutMS: 5000}
	sess, err := spawnSession(t.Context(), req, t.TempDir(), environment(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.spillClose)
	select {
	case <-sess.done:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	out, _, _ := sess.ring.snapshot(256)
	if sess.exitCode != 0 || string(out) != "terminal ready" {
		t.Fatalf("hardened terminal exit = %d, output = %q", sess.exitCode, out)
	}
}

func privateFixture(t *testing.T) *os.File {
	t.Helper()
	f, err := os.CreateTemp("/dev/shm", "hhub-private-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := errors.Join(f.Close(), os.Remove(f.Name())); err != nil {
			t.Error(err)
		}
	})
	return f
}

func openFixtureWorkdir(t *testing.T) *os.File {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte("in working directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}
