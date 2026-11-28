package gates

import (
	"os"
	"path/filepath"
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

func TestRollbackSmokeFindsNestedJust(t *testing.T) {
	t.Parallel()
	for _, step := range checkWorkflowSteps(t) {
		if step.Name == "N-1 rollback smoke" {
			if !strings.Contains(step.Run, `export PATH="$RUNNER_TEMP:$PATH"`) {
				t.Fatal("nested just recipes cannot find the copied executable")
			}
			checkRestoreOrder(t, step.Run)
			return
		}
	}
	t.Fatal("rollback smoke step is absent")
}

func TestCIConfiguresWorkerReclaimBeforeStack(t *testing.T) {
	t.Parallel()
	for _, step := range checkWorkflowSteps(t) {
		switch step.Name {
		case "Configure worker cgroups":
			if !strings.Contains(step.Run, "native.cgroupdriver=cgroupfs") ||
				!strings.Contains(step.Run, "sudo systemctl restart docker") ||
				!strings.Contains(step.Run, "docker info --format '{{.CgroupDriver}} {{.CgroupVersion}}'") ||
				!strings.Contains(step.Run, "= 'cgroupfs 2'") {
				t.Fatal("worker reclaim requires a verified cgroupfs v2 daemon")
			}
			return
		case "Prepare stack":
			t.Fatal("worker cgroups must be configured before the stack starts")
		}
	}
	t.Fatal("worker cgroup setup is absent")
}

type workflowStep struct {
	Name string `yaml:"name"`
	Run  string `yaml:"run"`
}

func checkWorkflowSteps(t *testing.T) []workflowStep {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []workflowStep `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow.Jobs["check"].Steps
}

func checkRestoreOrder(t *testing.T, commands string) {
	t.Helper()
	want := []string{
		`"$RUNNER_TEMP/just" backup with-session`,
		`"$RUNNER_TEMP/just" restore-drill`,
		`"$RUNNER_TEMP/just" nminus1-smoke`,
	}
	for line := range strings.SplitSeq(commands, "\n") {
		if strings.TrimSpace(line) == want[0] {
			want = want[1:]
			if len(want) == 0 {
				return
			}
		}
	}
	t.Fatalf("missing or out-of-order CI command %s", want[0])
}
