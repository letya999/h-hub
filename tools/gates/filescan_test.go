package gates

import "testing"

func TestRecipeArtifactsAreNotStateJSON(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "recipes/reviewed.json", "{}\n")
	if err := NoStateJSON(root); err != nil {
		t.Fatalf("reviewed recipe artifact refused: %v", err)
	}
	for _, rel := range []string{"recipes/nested/reviewed.json", "recipes/state.jsonl", "state.json"} {
		t.Run(rel, func(t *testing.T) {
			t.Parallel()
			bad := t.TempDir()
			writeFixture(t, bad, rel, "{}\n")
			if err := NoStateJSON(bad); err == nil {
				t.Fatalf("%s passed json-state", rel)
			}
		})
	}
}
