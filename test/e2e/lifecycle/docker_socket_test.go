//go:build hhube2e

package lifecycle

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/letya999/h-hub/internal/descriptor"
	"github.com/letya999/h-hub/shared/testkit"
)

// TestProductDockerSocketOnlySpawnController inspects the running
// product containers, not the generated file: the daemon mount table is
// the fact the deployment boundary cares about.
func TestProductDockerSocketOnlySpawnController(t *testing.T) {
	t.Parallel()
	f, err := descriptor.Load(filepath.Join("..", "..", "..", "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	d := testkit.NewDocker(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for _, service := range f.Services {
		if !service.Deploy {
			continue
		}
		insp, err := d.ContainerInspect(ctx, service.Name)
		if err != nil {
			t.Fatalf("inspect %s: %v", service.Name, err)
		}
		mounts := 0
		for _, m := range insp.Mounts {
			if m.Destination == "/var/run/docker.sock" {
				mounts++
			}
		}
		want := 0
		if service.Name == "spawn-controller" {
			want = 1
		}
		if mounts != want {
			t.Errorf("%s has %d docker socket mounts, want %d", service.Name, mounts, want)
		}
	}
}
