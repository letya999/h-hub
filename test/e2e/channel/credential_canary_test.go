//go:build hhube2e

package channel

import (
	"bufio"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	. "github.com/letya999/h-hub/test/e2e/harness"
)

const credentialCanaryProof = "adr.verified-secret-form.canary-isolation"

func watchCredentialCanary(f *workspaceProof, markers []string) func() {
	f.t.Helper()
	const checked = "credential boundaries checked"
	input := f.loadObserved("watch-credential-"+f.scope.Owner, "go", []workspaceStep{{Respond: checked}}, markers)
	return func() {
		f.t.Helper()
		f.chat("finish-credential-watch", input, checked)
		verifyMemoryScenario(f.t, input)
		assertCredentialStorageCanaries(f.t, f.container(), markers)
	}
}

func assertCredentialStorageCanaries(t *testing.T, runtime string, markers []string) {
	t.Helper()
	escaped := make([]string, 0, len(markers))
	for _, marker := range markers {
		escaped = append(escaped, regexp.QuoteMeta(marker))
	}
	pattern := regexp.MustCompile(strings.Join(escaped, "|"))
	assertDockerStreamLacks(t, pattern, "Postgres data, including deliveries and task events",
		"exec", StackContainer("postgres"), "pg_dumpall", "--data-only", "-U", "postgres")
	assertDockerStreamLacks(t, pattern, "Postgres logs", "logs", StackContainer("postgres"))
	assertDockerStreamLacks(t, pattern, "Hermes history, memory and runtime files",
		"exec", runtime, "tar", "-cf", "-", "/var/tmp", "/workspace")
	assertDockerStreamLacks(t, pattern, "Hermes runtime logs", "logs", runtime)
}

func assertDockerStreamLacks(t *testing.T, pattern *regexp.Regexp, surface string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "docker", args...)
	reader, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stream := bufio.NewReader(reader)
	found := pattern.MatchReader(stream)
	_, readErr := io.Copy(io.Discard, stream)
	if err := cmd.Wait(); err != nil || readErr != nil {
		t.Fatalf("could not inspect %s: %v, %v", surface, err, readErr)
	}
	if found {
		t.Fatalf("synthetic credential appeared in %s", surface)
	}
}
