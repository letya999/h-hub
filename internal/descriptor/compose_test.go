package descriptor

import (
	"strings"
	"testing"
)

func TestComposeDerivesEndpointsAndRenderMount(t *testing.T) {
	t.Parallel()
	f := &File{
		Postgres: Postgres{Image: "postgres", Mem: "128m", CPU: 1, Pids: 100, Volume: "postgres-data"},
		Volumes:  []Volume{{Name: "postgres-data"}, {Name: "hhub-render"}},
		Services: []Service{{
			Name: "spawn-controller", Zone: "control", Deploy: true, Database: "postgres",
			Endpoint: "http://broker-side-spawn:9000", Mem: "128m", CPU: 1, Pids: 100,
			Env:     []string{"HHUB_SUB", "HHUB_ENDPOINTS", "HHUB_WORKER_POLICY", "HHUB_RENDER_VOL", "HHUB_RENDER_DIR"},
			Volumes: []Mount{{Name: "hhub-render", Path: "/var/lib/hhub/render", RW: true}},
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
		"HHUB_RENDER_DIR: /var/lib/hhub/render",
		"hhub-render:/var/lib/hhub/render",
		"aliases: [broker-side-spawn]",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("compose misses %q:\n%s", want, text)
		}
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
