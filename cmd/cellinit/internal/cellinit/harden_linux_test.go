//go:build linux

package cellinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

func TestMCPImagePathDoesNotRequireEnvBinary(t *testing.T) {
	t.Parallel()
	args := []string{"/usr/bin/env", "PATH=/server:/usr/bin", "/server/mcp", "stdio"}
	peer := wv1.PeerBinding{Credential: "EXAMPLE_KEY,EXAMPLE_TOKEN", URL: "EXAMPLE_API_BASE"}
	if !WorkerCommand([]string{"mcp-peer-url", peer.Credential, peer.URL, "/server/mcp"}) {
		t.Fatal("worker refused multiple reviewed placeholders")
	}
	cmd, err := mcpCommand(t.Context(), args, peer)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/proc/self/exe", "shim", "0", "/server/mcp", "stdio"}; !slices.Equal(cmd.Args, want) {
		t.Fatalf("MCP child arguments = %q, want %q", cmd.Args, want)
	}
	if want := []string{"PATH=/server:/usr/bin", "HOME=/tmp", "TMPDIR=/tmp", "EXAMPLE_KEY=hhub-placeholder", "EXAMPLE_TOKEN=hhub-placeholder",
		"EXAMPLE_API_BASE=http://" + wv1.PeerLoopback}; !slices.Equal(cmd.Env, want) {
		t.Fatalf("MCP child environment = %q, want %q", cmd.Env, want)
	}
}

func TestMCPChildReadsReviewedTextAndJSONFile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ key, content string }{
		{"", "hhub-placeholder"},
		{"token", `{"token":"hhub-placeholder"}`},
	} {
		peer := wv1.PeerBinding{URL: "API_BASE", FileEnv: "TOKEN_FILE", JSONKey: tc.key}
		argv := []string{"/bin/sh", "-ec", `test "$(cat "$TOKEN_FILE")" = "$1"`, "fixture", tc.content}
		if !WorkerCommand(append([]string{"mcp-peer-file", "", peer.URL, peer.FileEnv, peer.JSONKey}, argv...)) {
			t.Fatal("worker refused the approved file-only binding")
		}
		cmd := hardenedCommand(t.Context(), argv, 1)
		if err := setConnectorPeerFile(cmd, peer, t.TempDir()); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		if err := errors.Join(err, closeSkillDescriptors(cmd)); err != nil {
			t.Fatalf("connector child could not read its credential file: %v: %s", err, out)
		}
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
