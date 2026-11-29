//go:build linux

package cellinit

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestCLIChildReceivesExactCredentialOnlyThroughConfiguration(t *testing.T) {
	t.Parallel()
	secret := rand.Text()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{exe, "inspect-cli", fmt.Sprintf("%x", sha256.Sum256([]byte(secret)))}
	cmd, err := cliCommand(t.Context(), argv, t.TempDir(), secret, "/dev/shm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closeSkillDescriptors(cmd); err != nil {
			t.Error(err)
		}
	})
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "checked child credential transport" {
		t.Fatalf("inspect hardened CLI child: exit=%v, proof=%t", err, string(out) == "checked child credential transport")
	}
}

func inspectCLIProcess(wantHash string) error {
	raw, err := os.ReadFile(filepath.Join(testkit.Env("GLAB_CONFIG_DIR", "/missing"), "config.yml"))
	if err != nil {
		return fmt.Errorf("open CLI config: %w", err)
	}
	var cfg struct {
		Hosts map[string]struct{ Token string }
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("decode CLI config: %w", err)
	}
	value := []byte(cfg.Hosts["localhost"].Token)
	if len(value) == 0 || fmt.Sprintf("%x", sha256.Sum256(value)) != wantHash {
		return errors.New("runtime config missing exact lease value")
	}
	for _, path := range []string{"/proc/self/environ", "/proc/self/cmdline"} {
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 || bytes.Contains(data, value) {
			return fmt.Errorf("private credential check failed for %s", path)
		}
	}
	return nil
}

func TestOnlyMatchingCallCanConsumeUnexpiredCLICredentialOnce(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "lease")
	lease := wv1.CLICredential{Value: rand.Text(), Call: "owner", ExpiresAt: time.Now().Add(time.Minute).Unix()}
	install := func() {
		data, err := json.Marshal(lease)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	install()
	if _, err := consumeCLI(file, "different"); err == nil {
		t.Fatal("different call consumed delivery")
	}
	if got, err := consumeCLI(file, "owner"); err != nil || got.Value != lease.Value {
		t.Fatal("matching call did not receive its credential")
	}
	if _, err := consumeCLI(file, "owner"); err == nil {
		t.Fatal("credential reused")
	}
	lease.ExpiresAt = time.Now().Add(-time.Second).Unix()
	install()
	if _, err := consumeCLI(file, "owner"); err == nil {
		t.Fatal("expired credential was consumed")
	}
}
