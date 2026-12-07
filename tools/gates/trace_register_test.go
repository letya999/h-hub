package gates

import (
	"strings"
	"testing"
)

func TestTraceChecksProofWithoutPhaseFiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, omitted, ref, extra, status, want string
	}{
		{"deferred proof", "", "", "", "deferred", ""},
		{"unknown test reference", "", "sys.unregistered", "", "deferred", "unregistered sys.unregistered"},
		{"unknown proof row", "", "", "| `adr.foreign.id` | deferred | owner | — | Forbidden path must fail. |\n", "deferred", "undeclared adr.foreign.id"},
		{"missing declared ID", "store-missing", "", "", "deferred", "unregistered sys.store-missing"},
		{"invalid status", "", "", "", "scheduled", "incomplete row"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFixture(t, root, "docs/proof.md", traceFixtureRows(tc.omitted, tc.status)+tc.extra)
			if tc.ref != "" {
				writeFixture(t, root, "x_test.go", "// req: "+tc.ref)
			}
			checkExpectedRefusal(t, Trace(root), tc.want)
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
	const owner, moved = "2026-12-01-demo.md", "adr.old.policy"
	writeFixture(t, root, "adr/"+owner, "See adr.other.foreign. Owns adr.demo.scoped.\nOwns transferred invariant `"+moved+"`.\n")
	adrs, err := adrIndex(root)
	if err != nil || adrs[moved] != owner {
		t.Fatalf("transferred invariant has incorrect ownership: %v, %v", adrs, err)
	}
	if adrs["adr.demo.scoped"] != owner {
		t.Fatal("missing invariant declared in the ADR")
	}
	for _, id := range []string{"adr.other.foreign", "adr.demo.foreign", "adr.demo.scoped.extra", "adr.missing.scoped"} {
		if _, exists := adrs[id]; exists {
			t.Errorf("accepted undeclared ID %s", id)
		}
	}
	writeFixture(t, root, "docs/proof.md", traceFixtureRows("", "deferred")+"| `adr.demo.scoped` | deferred | owner | — | Forbidden path must fail. |\n")
	checkExpectedRefusal(t, Trace(root), "unregistered "+moved)
	writeFixture(t, root, "adr/2026-12-01-old.md", moved+"\n")
	_, err = adrIndex(root)
	checkExpectedRefusal(t, err, "declared by both")
}
