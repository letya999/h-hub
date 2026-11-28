package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/letya999/h-hub/internal/descriptor"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestRenderEdges(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.service-edges.rendered-table")
	f, err := descriptor.Load(filepath.Join("..", "..", "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := edges.Parse(renderEdges(f))
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range [][3]string{
		{"identity-hub", "operator", "ActAs"},
		{"task-engine", "operator", "CreateJob"},
		{"spawn-controller", "operator", "GetSpace"},
	} {
		if !tab.Allows(edge[0], edge[1], edge[2]) {
			t.Fatalf("missing rendered edge %v", edge)
		}
	}
	testkit.Deny(t, "adr.service-edges.rendered-table",
		!tab.Allows("task-engine", "operator", "ClaimNext"))
}

func TestWorkerPolicyDistributedToBothConsumers(t *testing.T) {
	t.Parallel()
	f, err := descriptor.Load(filepath.Join("..", "..", "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range f.Services {
		if f.Services[i].Name == "spawn-controller" {
			f.Services[i].Workers.MaxTotal = 3
		}
	}
	var files []byte
	for _, service := range []string{"spawn-controller", "tool-hub"} {
		data := distributedPolicy(t, service, f)
		if files != nil && string(data) != string(files) {
			t.Fatal("consumers received different worker policy documents")
		}
		files = data
	}
	var decoded struct {
		MaxTotal int `json:"max_total"`
	}
	if err := json.Unmarshal(files, &decoded); err != nil || decoded.MaxTotal != 3 {
		t.Fatalf("distributed max_total = %d, %v", decoded.MaxTotal, err)
	}
}

func TestWorkerPolicyDistributionRefusesCorruptPolicy(t *testing.T) {
	t.Parallel()
	f, err := descriptor.Load(filepath.Join("..", "..", "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range f.Services {
		if f.Services[i].Name == "spawn-controller" {
			f.Services[i].Workers.MaxTotal = 0
		}
	}
	if err := writeWorkerPolicy(t.TempDir(), "tool-hub", f); err == nil {
		t.Fatal("corrupt worker policy was distributed")
	}
}

func distributedPolicy(t *testing.T, service string, f *descriptor.File) []byte {
	t.Helper()
	dst := filepath.Join(t.TempDir(), service)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeWorkerPolicy(dst, service, f); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "worker-policy.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
