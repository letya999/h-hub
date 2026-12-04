package descriptor

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestComposeDerivesEndpointsAndStorageMounts(t *testing.T) {
	t.Parallel()
	f := &File{
		Postgres: Postgres{Image: "postgres", Mem: "128m", CPU: 1, Pids: 100, Volume: "postgres-data"},
		Volumes:  []Volume{{Name: "postgres-data"}, {Name: "hhub-render"}, {Name: "hhub-workspace"}},
		Services: []Service{{
			Name: "spawn-controller", Zone: "control", Deploy: true, Database: "postgres",
			Endpoint: "http://broker-side-spawn:9000", Mem: "128m", CPU: 1, Pids: 100,
			Env: []string{"HHUB_SUB", "HHUB_ENDPOINTS", "HHUB_WORKER_POLICY", "HHUB_STORAGE"},
			Volumes: []Mount{
				{Name: "hhub-render", Path: "/var/lib/hhub/render", RW: true},
			},
		}, {
			Name: "tool-hub", Zone: "agent", Deploy: true, Database: "postgres",
			Endpoint: "http://tool-hub:9000", Mem: "128m", CPU: 1, Pids: 100,
			Env: []string{"HHUB_WORKSPACE_DIR"},
			Volumes: []Mount{
				{Name: "hhub-workspace", Path: "/var/lib/hhub/files", RW: true},
			},
		}},
	}
	out, err := f.Compose()
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{
		"HHUB_ENDPOINTS: spawn-controller=http://broker-side-spawn:9000",
		"HHUB_WORKER_POLICY: /etc/hhub/worker-policy.json",
		"HHUB_STORAGE: ${HHUB_PROJECT:-hhub}_hhub-render:/var/lib/hhub/render ${HHUB_PROJECT:-hhub}_hhub-workspace:/var/lib/hhub/files",
		"HHUB_WORKSPACE_DIR: /var/lib/hhub/files",
		"hhub-render:/var/lib/hhub/render",
		"hhub-workspace:/var/lib/hhub/files",
		"aliases: [broker-side-spawn]",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("compose misses %q:\n%s", want, text)
		}
	}
}

func TestComposeProfilesOptionalInfrastructure(t *testing.T) {
	t.Parallel()
	f, err := Load(filepath.Join(repoRoot(t), "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.Compose()
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{
		"scripted-model:\n    image: hhub-scripted-model:local\n    restart: unless-stopped\n    profiles: [test]",
		"profiles: [cliproxy]",
		"image: ${CLIPROXY_IMAGE:-cliproxy-pin-not-set}",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("compose misses %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "test-dockerd:") || strings.Contains(text, "test-docker-data:") {
		t.Fatal("compose must not own the per-run Docker fixture")
	}
	if got := strings.Count(text, "- /var/run/docker.sock:/var/run/docker.sock"); got != 1 {
		t.Fatalf("product compose has %d docker socket mounts, want one", got)
	}
}

func TestEndpointsOnlyDeployedServices(t *testing.T) {
	t.Parallel()
	f := &File{Services: []Service{
		{Name: "credential-broker", Deploy: true, Endpoint: "http://broker-a:9000"},
		{Name: "harness-runtime", Endpoint: "http://runtime:9000"},
	}}
	got := f.Endpoints()
	if got["credential-broker"] != "http://broker-a:9000" || len(got) != 1 {
		t.Fatalf("unexpected endpoints %#v", got)
	}
}

func TestComposeUsesTheInstalledCatalogOrigin(t *testing.T) {
	t.Parallel()
	f, err := Load(filepath.Join(repoRoot(t), "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f.CatalogSources.MCPRegistry = "https://mirror.example/mcp/"
	encoded, err := f.CatalogSources.Encode()
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.Compose()
	if err != nil || !strings.Contains(string(out), "HHUB_CATALOG_SOURCES: "+strconv.Quote(encoded)) {
		t.Fatalf("installed catalog mirror was not projected to egress: %v", err)
	}
	f.CatalogSources.MCPRegistry = "http://mirror.example/mcp/"
	if _, err := f.Compose(); err == nil {
		t.Fatal("non-HTTPS catalog origin was accepted")
	}
}

func TestComposeUsesTheInstalledWebSearchProvider(t *testing.T) {
	t.Parallel()
	f, err := Load(filepath.Join(repoRoot(t), "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f.WebSearch.Adapter, f.WebSearch.Endpoint = "searxng-json", "https://search.example.com/search"
	raw, err := f.WebSearch.Encode()
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.Compose()
	if err != nil || !strings.Contains(string(out), "HHUB_EGRESS_WEB_SEARCH: "+strconv.Quote(raw)) {
		t.Fatalf("installed search peer was not projected to egress: %v", err)
	}
	f.WebSearch.Endpoint = "https://search.example.com/search?override=1"
	if err := f.Validate(); err == nil {
		t.Fatal("provider accepted a fixed query outside the adapter")
	}
}
