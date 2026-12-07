//go:build hhube2e

package channel

import (
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestPinnedHermesIgnoresNativeMemory(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.harness-boundary.native-memory-off")
	f := newMemoryFlow(t, "native")
	checkReferenceHermesTools(t, f.workspaceProof, "hub-memory-offered", "memory_search", true)
	const fact = "Native memory canary must stay out of the model request."
	const seed = `set -eu
mkdir -p /var/tmp/memories
printf '%s\n' "$1" > /var/tmp/memories/MEMORY.md
printf '%s\n' "$1" > /var/tmp/memories/USER.md`
	if raw, err := ExecDocker(f.container(), "sh", "-c", seed, "sh", fact); err != nil {
		t.Fatalf("seed the pinned Hermes native store: %v: %s", err, raw)
	}
	checkReferenceHermesTools(t, f.workspaceProof, "native-memory-hidden", "memory", false)
	input := f.load("native-memory-ignored", []workspaceStep{{
		SystemLacks: []string{fact}, Respond: "Native memory stayed disabled.",
	}})
	f.chat("native-memory-ignored", input, "Native memory stayed disabled.")
	verifyMemoryScenario(t, input)
	testkit.Deny(t, "adr.harness-boundary.native-memory-off", true)
}
