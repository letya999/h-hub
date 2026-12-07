//go:build linux

package cellinit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/testkit"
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
	if len(os.Args) == 2 && os.Args[1] == "inspect-mcp-env" {
		if err := inspectMCPEnvironment(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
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
	peer := "EXAMPLE_KEY"
	cmd, err := mcpCommand(t.Context(), wv1.MCPProgram{Argv: args, CredentialEnv: peer}, []byte("secret-value"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/proc/self/exe", "shim", "0", "/server/mcp", "stdio"}; !slices.Equal(cmd.Args, want) {
		t.Fatalf("MCP child arguments = %q, want %q", cmd.Args, want)
	}
	if want := []string{"PATH=/server:/usr/bin", "HOME=/tmp", "TMPDIR=/tmp", "EXAMPLE_KEY=secret-value"}; !slices.Equal(cmd.Env, want) {
		t.Fatalf("MCP child environment = %q, want %q", cmd.Env, want)
	}
	if _, err := mcpCommand(t.Context(), wv1.MCPProgram{Argv: args, CredentialEnv: "MISSING_KEY"}, nil); err == nil {
		t.Fatal("a credentialed connector started without its lease value")
	}
}

func TestMCPWorkerUsesEverySealedField(t *testing.T) {
	t.Parallel()
	program := wv1.MCPProgram{Argv: []string{"/server/mcp"}, CredentialEnv: "EXAMPLE_KEY,EXAMPLE_USER"}
	cmd, err := mcpCommand(t.Context(), program, []byte(`["fixture-token","fixture-user"]`))
	if err != nil || !slices.Contains(cmd.Env, "EXAMPLE_KEY=fixture-token") || !slices.Contains(cmd.Env, "EXAMPLE_USER=fixture-user") {
		t.Fatal("reviewed values were not assigned to their worker variables")
	}
	if _, err := mcpCommand(t.Context(), program, []byte(`["fixture-token"]`)); err == nil {
		t.Fatal("worker command accepted a partial credential envelope")
	}
	cmd, err = mcpCommand(t.Context(), program, []byte(`["fixture-token",""]`))
	if err != nil || slices.ContainsFunc(cmd.Env, func(entry string) bool { return strings.HasPrefix(entry, "EXAMPLE_USER=") }) {
		t.Fatal("worker passed an omitted optional field to the child")
	}
	if !workerValuesReflected([]byte(`{"value":"fixture-user"}`), []string{"fixture-token", "fixture-user"}) {
		t.Fatal("worker output leaked an additional credential field")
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

func TestMCPChildEnvironmentReadsOnlyApprovedNames(t *testing.T) {
	t.Parallel()
	const invariant = "adr.mcp-inventory-admission.review-boundary"
	testkit.Req(t, invariant)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	probe := exec.CommandContext(t.Context(), exe, "inspect-mcp-env")
	probe.Env = []string{"APP_REGION=fixture-region", "HOST_FIXTURE=environment-from-test", "API_KEY=opaque-image-default"}
	out, err := probe.CombinedOutput()
	testkit.Deny(t, invariant, err == nil && string(out) == "checked isolated STDIO environment")
}

func inspectMCPEnvironment() error {
	program := wv1.MCPProgram{Environment: []string{"APP_REGION"}, CredentialEnv: "API_KEY",
		Argv: []string{"/bin/sh", "-ec", `test "$APP_REGION" = fixture-region
			test -z "${HOST_FIXTURE+x}"
			test "$API_KEY" = lease-secret
			printf 'checked isolated STDIO environment'`}}
	cmd, err := mcpCommand(context.Background(), program, []byte("lease-secret"))
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run hardened STDIO probe: %w", err)
	}
	return nil
}
