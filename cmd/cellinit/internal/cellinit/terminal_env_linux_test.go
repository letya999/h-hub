//go:build linux

package cellinit

import (
	"strings"
	"testing"
)

// TestBaseTerminalEnvToolchains pins the child environment contract:
// workspace bin/ is first on PATH for agent-installed executables,
// rustup finds its toolchain through RUSTUP_HOME (without it the rustup
// shim cannot resolve cargo), and build caches live on the writable
// /cache tmpfs rather than the read-only rootfs.
func TestBaseTerminalEnvToolchains(t *testing.T) {
	t.Parallel()
	env := baseTerminalEnv()
	if !strings.HasPrefix(env["PATH"], "/workspace/bin:") {
		t.Fatalf("PATH = %q, workspace bin/ must be first", env["PATH"])
	}
	if env["RUSTUP_HOME"] != "/usr/local/rustup" {
		t.Fatalf("RUSTUP_HOME = %q, rustup shim cannot resolve the toolchain without it", env["RUSTUP_HOME"])
	}
	if env["CARGO_HOME"] != "/cache/cargo" {
		t.Fatalf("CARGO_HOME = %q, must be the writable cache tmpfs", env["CARGO_HOME"])
	}
	for _, key := range []string{"GOCACHE", "GOMODCACHE", "CARGO_TARGET_DIR", "UV_CACHE_DIR"} {
		if !strings.HasPrefix(env[key], "/cache/") {
			t.Fatalf("%s = %q, build caches must live on the writable tmpfs", key, env[key])
		}
	}
}
