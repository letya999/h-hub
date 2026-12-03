package worker

import (
	"strings"
	"testing"
)

func TestStoredWorkerSpecIgnoresSchemaOrderOnly(t *testing.T) {
	t.Parallel()
	const stored = `{"oci":{"command":{"parameters":{"type":"object","properties":{},"additionalProperties":false}}}}`
	const claimed = `{"oci":{"command":{"parameters":{"additionalProperties":false,"properties":{},"type":"object"}}}}`
	if !sameWorkerSpec(stored, claimed) {
		t.Fatal("reordered parameters changed the approved worker")
	}
	if sameWorkerSpec(stored, strings.Replace(claimed, "false", "true", 1)) {
		t.Fatal("a changed parameter schema reused the approved worker")
	}
}
