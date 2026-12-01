//go:build hhube2e

package lifecycle

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/internal/descriptor"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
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
	postgres, err := d.ContainerInspect(ctx, StackContainer("postgres"))
	if err != nil {
		t.Fatalf("inspect postgres: %v", err)
	}
	storage := expectedDeploymentStorage(t, postgres, f.Postgres.Volume)
	for _, service := range f.Services {
		if !service.Deploy {
			continue
		}
		insp, err := d.ContainerInspect(ctx, StackContainer(service.Name))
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
		checkDeploymentStorage(t, service.Name, insp, storage)
	}
}

type deploymentStorage struct {
	owners                   map[string]string
	database, databaseSource string
}

func expectedDeploymentStorage(t *testing.T, postgres testkit.Inspect, database string) deploymentStorage {
	t.Helper()
	project := postgres.Config.Labels["com.docker.compose.project"]
	if project == "" {
		t.Fatal("postgres inspect has no Compose project label")
	}
	prefix := project + "_"
	storage := deploymentStorage{database: prefix + database, owners: map[string]string{
		prefix + "hhub-render":            "spawn-controller",
		prefix + "hhub-workspace":         "tool-hub",
		prefix + "hhub-skill-projections": "tool-hub",
		prefix + "memory-vault":           "memory-hub",
	}}
	for _, m := range postgres.Mounts {
		if m.Name == storage.database && m.Type == "volume" {
			storage.databaseSource = m.Source
		}
	}
	if storage.databaseSource == "" {
		t.Fatalf("postgres is missing its named database volume %s", storage.database)
	}
	return storage
}

func checkDeploymentStorage(t *testing.T, service string, insp testkit.Inspect, storage deploymentStorage) {
	t.Helper()
	counts := map[string]int{}
	for _, m := range insp.Mounts {
		if m.Name == storage.database || overlappingMountSource(m.Source, storage.databaseSource) {
			t.Errorf("%s mounts postgres storage at %s", service, m.Destination)
		}
		owner, managed := storage.owners[m.Name]
		if !managed {
			continue
		}
		counts[m.Name]++
		if owner != service || !m.RW || m.Type != "volume" {
			t.Errorf("%s mounts %s at %s (type %s, rw %t), want a writable volume owned by %s",
				service, m.Name, m.Destination, m.Type, m.RW, owner)
		}
	}
	for name, owner := range storage.owners {
		if service == owner && counts[name] != 1 {
			t.Errorf("%s has %d mounts of %s, want one", service, counts[name], name)
		}
	}
}

func overlappingMountSource(a, b string) bool {
	return a != "" && (a == b || strings.HasPrefix(a, strings.TrimSuffix(b, "/")+"/") ||
		strings.HasPrefix(b, strings.TrimSuffix(a, "/")+"/"))
}
