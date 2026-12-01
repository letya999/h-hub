package gates

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestLiveRegistryStepRunsGoInDevImage(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "live.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct{ Name, Run string } `yaml:"steps"`
		}
	}
	if err := yaml.Unmarshal(body, &workflow); err != nil {
		t.Fatal(err)
	}
	for _, step := range workflow.Jobs["integration"].Steps {
		if step.Name == "Verify official registry responses" {
			cmd := strings.Fields(step.Run)
			image := slices.Index(cmd, "hhub-dev:local")
			if image < 0 || len(cmd) <= image+2 || cmd[image+1] != "go" || cmd[image+2] != "test" {
				t.Fatalf("expected go test directly after the dev image, got %q", step.Run)
			}
			return
		}
	}
	t.Fatal("missing live registry step")
}
