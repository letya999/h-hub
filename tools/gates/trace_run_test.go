package gates

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestTraceExecutedRequiresPassedRefusal(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.test\n")
	row := "| `sys.store-missing` | proved | task-engine | [TestMissing](../test/e2e/missing_test.go#TestMissing) | Missing database refuses startup. |\n"
	writeFixture(t, root, "docs/proof.md", row)
	for _, tc := range []struct {
		name, action, output string
		wantError            bool
	}{
		{"passed refusal", "pass", "TRACE_DENY sys.store-missing\n", false},
		{"label only", "pass", "no refusal\n", true},
		{"failed test", "fail", "TRACE_DENY sys.store-missing\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			for _, ev := range []testEvent{
				{Action: "run", Package: "example.test/test/e2e", Test: "TestMissing"},
				{Action: "output", Package: "example.test/test/e2e", Test: "TestMissing", Output: "TRACE_REQ sys.store-missing\n"},
				{Action: "output", Package: "example.test/test/e2e", Test: "TestMissing", Output: tc.output},
				{Action: tc.action, Package: "example.test/test/e2e", Test: "TestMissing"},
			} {
				if err := json.NewEncoder(&out).Encode(ev); err != nil {
					t.Fatal(err)
				}
			}
			checkTraceResult(t, TraceExecuted(root, bytes.NewReader(out.Bytes())), tc.wantError)
			checkTraceResult(t, TraceSelected(root, &out, map[string]bool{"TestMissing": true}), tc.wantError)
		})
	}
	checkTraceResult(t, TraceSelected(root, bytes.NewReader(nil), map[string]bool{"TestMissing": true}), true)
	checkTraceResult(t, TraceSelected(root, bytes.NewReader(nil), map[string]bool{}), false)
}

func checkTraceResult(t *testing.T, err error, wantError bool) {
	t.Helper()
	if (err != nil) != wantError {
		t.Fatalf("trace result: %v", err)
	}
}
