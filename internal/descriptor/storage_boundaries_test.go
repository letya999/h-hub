package descriptor

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDescriptorConfinesWorkspaceMountsToTheirOwners(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ volume, foreign string }{
		{"hhub-workspace", "spawn-controller"},
		{"hhub-skill-projections", "spawn-controller"},
		{"hhub-render", "tool-hub"},
	} {
		t.Run(test.volume, func(t *testing.T) {
			t.Parallel()
			f := loadDeploymentFixture(t)
			mount := Mount{Name: test.volume, Path: "/other-service-storage"}
			s := deploymentService(t, f, test.foreign)
			s.Volumes = append(s.Volumes, mount)
			assertBoundaryViolation(t, f, test.volume)
		})
	}
	f := loadDeploymentFixture(t)
	f.Infrastructure[0].Volumes = append(f.Infrastructure[0].Volumes,
		Mount{Name: "hhub-skill-projections", Path: "/derived"})
	assertBoundaryViolation(t, f, "hhub-skill-projections")
}

func TestDescriptorRequiresOneWritableMountAtTheOwner(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		change func([]Mount, int) []Mount
	}{
		{"missing", func(m []Mount, i int) []Mount { return slices.Delete(m, i, i+1) }},
		{"readonly", func(m []Mount, i int) []Mount { m[i].RW = false; return m }},
		{"duplicate", func(m []Mount, i int) []Mount {
			copy := m[i]
			copy.Path = "/second-workspace"
			return append(m, copy)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := loadDeploymentFixture(t)
			s := deploymentService(t, f, "tool-hub")
			i := slices.IndexFunc(s.Volumes, func(m Mount) bool { return m.Name == "hhub-workspace" })
			if i < 0 {
				t.Fatal("tool-hub workspace fixture is missing")
			}
			s.Volumes = test.change(s.Volumes, i)
			assertBoundaryViolation(t, f, "hhub-workspace")
		})
	}
}

func TestDescriptorConfinesProductDatabaseStorage(t *testing.T) {
	t.Parallel()
	for _, volume := range []string{"postgres-data", "broker-data"} {
		t.Run(volume, func(t *testing.T) {
			t.Parallel()
			f := loadDeploymentFixture(t)
			s := deploymentService(t, f, "tool-hub")
			s.Volumes = append(s.Volumes, Mount{Name: volume, Path: "/foreign-database"})
			assertBoundaryViolation(t, f, volume)
		})
	}
	f := loadDeploymentFixture(t)
	f.Postgres.Volume = "hhub-workspace"
	assertBoundaryViolation(t, f, "Postgres cannot use")
}

func TestDescriptorRejectsProductAccessToDockerSocket(t *testing.T) {
	t.Parallel()
	f := loadDeploymentFixture(t)
	s := deploymentService(t, f, "tool-hub")
	s.Env = append(s.Env, "HHUB_DOCKER_SOCK")
	assertBoundaryViolation(t, f, "Docker socket belongs to spawn-controller")
	s.Env = s.Env[:len(s.Env)-1]
	s.Volumes = append(s.Volumes, Mount{Name: "test-docker-sock", Path: "/test-engine"})
	assertBoundaryViolation(t, f, "test-docker-sock")
	s.Volumes[len(s.Volumes)-1] = Mount{Name: "cliproxy-auth", Path: "/run/docker.sock"}
	assertBoundaryViolation(t, f, "/run/docker.sock")
}

func loadDeploymentFixture(t *testing.T) *File {
	t.Helper()
	f, err := Load(filepath.Join(repoRoot(t), "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func deploymentService(t *testing.T, f *File, name string) *Service {
	t.Helper()
	i := slices.IndexFunc(f.Services, func(s Service) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("deployment fixture has no %s service", name)
	}
	return &f.Services[i]
}

func assertBoundaryViolation(t *testing.T, f *File, want string) {
	t.Helper()
	if err := f.Validate(); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected descriptor rejection containing %q, got %v", want, err)
	}
}
