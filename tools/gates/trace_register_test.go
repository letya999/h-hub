package gates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTraceChecksProofWithoutPhaseFiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, omitted, ref, status, want string
	}{
		{"deferred proof", "", "", "deferred", ""},
		{"unknown test reference", "", "sys.unregistered", "deferred", "unregistered sys.unregistered"},
		{"missing declared ID", "store-missing", "", "deferred", "unregistered sys.store-missing"},
		{"invalid status", "", "", "scheduled", "incomplete row"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFixture(t, root, "docs/proof.md", traceFixtureRows(tc.omitted, tc.status))
			if tc.ref != "" {
				mustTraceFile(t, filepath.Join(root, "x_test.go"), "// req: "+tc.ref)
			}
			err := Trace(root)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Trace() = %v, want %q", err, tc.want)
			}
		})
	}
}

func traceFixtureRows(omitted, status string) string {
	var register strings.Builder
	for slug := range sysIDs {
		if slug != omitted {
			register.WriteString("| `sys." + slug + "` | " + status + " | owner | — | Forbidden path must fail. |\n")
		}
	}
	return register.String()
}

func TestADRProofRequiresDeclarationInOwningFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "adr/2026-12-01-demo.md", "See adr.other.foreign. Owns adr.demo.scoped.\n")
	adrs, err := adrIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkID("adr.demo.scoped", adrs, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"adr.demo.foreign", "adr.demo.scoped.extra", "adr.missing.scoped"} {
		if err := checkID(id, adrs, nil); err == nil {
			t.Errorf("accepted undeclared ID %s", id)
		}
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
