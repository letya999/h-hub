package descriptor

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestComposeRetainsHarnessImageBeforeStartingSpawn(t *testing.T) {
	t.Parallel()
	f, err := Load(filepath.Join(repoRoot(t), "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.Compose()
	if err != nil {
		t.Fatal(err)
	}
	config := string(out)
	for _, want := range []string{
		"runtime-image:\n    image: " + runtimeImage + "\n    pull_policy: never",
		"command: [\"test -x /svc\"]\n    network_mode: none\n    read_only: true\n    restart: \"no\"",
		"HHUB_RUNTIME_IMAGE: " + runtimeImage,
		"runtime-image: {condition: service_completed_successfully}",
	} {
		if !strings.Contains(config, want) {
			t.Errorf("compose misses %q", want)
		}
	}
}
