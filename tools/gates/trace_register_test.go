package gates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTraceRejectsUnknownReferenceAndMissingID(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, omitted, ref, phase, want string
	}{
		{"unknown test reference", "", "sys.unregistered", "S5", "unregistered sys.unregistered"},
		{"missing declared ID", "store-missing", "", "6", "unregistered sys.store-missing"},
		{"unknown phase", "", "", "7", "assigned to unknown phase 7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFixture(t, root, "docs/decisions.md", "# Decisions\n")
			writeFixture(t, root, "docs/phases/plan.md", "| 6 | Known phase |\n| S5 | Proof review |\n")
			var register strings.Builder
			for slug := range sysIDs {
				if slug != tc.omitted {
					register.WriteString("| `sys." + slug + "` | deferred:" + tc.phase + " | owner | — | Forbidden path must fail. |\n")
				}
			}
			mustTraceFile(t, filepath.Join(root, "docs", "proof.md"), register.String())
			if tc.ref != "" {
				mustTraceFile(t, filepath.Join(root, "x_test.go"), "// req: "+tc.ref)
			}
			if err := Trace(root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Trace() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCondensedDecisionRequiresCompleteID(t *testing.T) {
	t.Parallel()
	adrs := map[string]map[string]bool{"archived": nil}
	if err := checkADRID("adr.archived.invariant", "archived.invariant", adrs); err != nil {
		t.Fatal(err)
	}
	if err := checkADRID("adr.archived.invariant.extra", "archived.invariant.extra", adrs); err == nil {
		t.Fatal("accepted an ID with an extra segment")
	}
}

func mustTraceDir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustTraceFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
