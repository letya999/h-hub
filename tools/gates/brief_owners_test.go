package gates

import (
	"strings"
	"testing"
)

func TestBriefNamesNewOwnership(t *testing.T) {
	t.Parallel()
	table := ownedItem{"table", "demo.items"}
	current := map[ownedItem]string{table: "demo"}
	if err := checkBriefAdditions(current, nil, nil); err == nil || !strings.Contains(err.Error(), table.name) {
		t.Fatalf("expected missing declaration for %s, got %v", table.name, err)
	}
	if err := checkBriefAdditions(current, nil, current); err != nil {
		t.Fatal(err)
	}
}
