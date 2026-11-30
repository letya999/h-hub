package gates

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestWorkflowYAML(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join(repoRoot(t), ".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var workflow map[string]any
		if err := yaml.Unmarshal(body, &workflow); err != nil {
			t.Errorf("%s: %v", filepath.Base(file), err)
		}
	}
}

func TestWorkflowGraph(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var graph struct {
		Jobs map[string]struct {
			Needs yaml.Node `yaml:"needs"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(body, &graph); err != nil {
		t.Fatal(err)
	}
	node := graph.Jobs["ci-ok"].Needs
	var needs []string
	if err := node.Decode(&needs); err != nil {
		t.Fatal(err)
	}
	for _, job := range []string{"changes", "build", "static", "unit-db", "e2e", "rehearsal"} {
		if _, exists := graph.Jobs[job]; !exists || !slices.Contains(needs, job) {
			t.Errorf("ci-ok must aggregate %s", job)
		}
	}
}
