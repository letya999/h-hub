package gates

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestTraceExecutedRequiresPassedRefusal(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.test\n")
	row := "| `sys.store-missing` | proved | task-engine | [TestMissing](../test/e2e/missing_test.go#TestMissing) | Missing database refuses startup. |\n"
	writeFixture(t, root, "docs/proof.md", row)
	for _, tc := range []struct {
		name, scenario, action, output, child, want string
	}{
		{"passed refusal", "TestMissing", "pass", "TRACE_DENY sys.store-missing\n", "", ""},
		{"label only", "TestMissing", "pass", "no refusal\n", "", "unproved scenarios"},
		{"failed test", "TestMissing", "fail", "TRACE_DENY sys.store-missing\n", "", "unproved scenarios"},
		{"passed subtest", "TestMissing/subtest", "pass", "TRACE_DENY sys.store-missing\n", "pass", ""},
		{"failed subtest", "TestMissing/subtest", "pass", "TRACE_DENY sys.store-missing\n", "fail", "unproved scenarios"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			for _, ev := range []testEvent{
				{Action: "run", Package: "example.test/test/e2e", Test: "TestMissing"},
				{Action: "output", Package: "example.test/test/e2e", Test: "TestMissing", Output: "TRACE_REQ sys.store-missing\n"},
				{Action: "output", Package: "example.test/test/e2e", Test: tc.scenario, Output: tc.output},
				{Action: tc.child, Package: "example.test/test/e2e", Test: tc.scenario},
				{Action: tc.action, Package: "example.test/test/e2e", Test: "TestMissing"},
			} {
				if err := json.NewEncoder(&out).Encode(ev); err != nil {
					t.Fatal(err)
				}
			}
			checkExpectedRefusal(t, TraceExecuted(root, bytes.NewReader(out.Bytes())), tc.want)
			checkExpectedRefusal(t, TraceSelected(root, &out, map[string]bool{"TestMissing": true}), tc.want)
		})
	}
	checkExpectedRefusal(t, TraceSelected(root, bytes.NewReader(nil), map[string]bool{"TestMissing": true}), "unproved scenarios")
	checkExpectedRefusal(t, TraceSelected(root, bytes.NewReader(nil), map[string]bool{}), "")
}

func TestPassingProofRequiresCIRunAndAncestor(t *testing.T) {
	t.Parallel()
	root, commit := gitRepo(t)
	commit("test: record evidence", "changed.txt")
	head, err := gitOut(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	commit("test: review evidence", "reviewed.txt")
	sha := "`" + strings.TrimSpace(head) + "`"
	const ci = "[CI run](https://github.com/letya999/h-hub/actions/runs/1234)"
	check := func(line, want string) {
		writeFixture(t, root, "docs/proof.md", line+"\n"+traceFixtureRows("", "deferred"))
		checkExpectedRefusal(t, Trace(root), want)
	}
	check("- passing "+ci+" "+sha, "")
	check("- passing "+sha, "needs a CI run link")
	check("- passing "+ci, "needs a CI run link")
	check("- passing "+ci+" "+sha[:8]+"`", "needs a CI run link")
	check("- passing "+strings.Replace(ci, "/h-hub/", "/other/", 1)+" "+sha, "needs a CI run link")
	gitRun(t, root, "checkout", "--detach", "origin/main")
	check("- passing "+ci+" "+sha, "is not an ancestor of HEAD")
}
