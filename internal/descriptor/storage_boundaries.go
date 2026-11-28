package descriptor

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

func checkStorageBoundaries(f *File) error {
	owners := map[string]string{
		"broker-data":            "credential-broker",
		"hhub-render":            "spawn-controller",
		"hhub-workspace":         "tool-hub",
		"hhub-skill-projections": "tool-hub",
		"test-docker-sock":       "infrastructure/test-dockerd",
	}
	if owner, reused := owners[f.Postgres.Volume]; reused {
		return fmt.Errorf("descriptor: Postgres cannot use the volume owned by %s", owner)
	}
	owners[f.Postgres.Volume] = "Postgres"
	for _, s := range f.Services {
		if err := checkServiceDevices(s); err != nil {
			return err
		}
		if err := checkOwnedMounts(s.Name, s.Volumes, owners, s.Deploy); err != nil {
			return err
		}
	}
	for _, i := range f.Infrastructure {
		if err := checkOwnedMounts("infrastructure/"+i.Name, i.Volumes, owners, false); err != nil {
			return err
		}
	}
	return nil
}

func checkServiceDevices(s Service) error {
	if slices.Contains(s.Env, "HHUB_DOCKER_SOCK") && s.Name != "spawn-controller" {
		return fmt.Errorf("descriptor: %s: Docker socket belongs to spawn-controller", s.Name)
	}
	if (s.Database == "sqlcipher") != (s.Name == "credential-broker") {
		return fmt.Errorf("descriptor: %s: SQLCipher belongs to credential-broker", s.Name)
	}
	return nil
}

func checkOwnedMounts(subject string, mounts []Mount, owners map[string]string, required bool) error {
	seen := map[string]bool{}
	for _, m := range mounts {
		owner, protected := owners[m.Name]
		if !protected {
			continue
		}
		if owner != subject || !m.RW || seen[m.Name] {
			return fmt.Errorf("descriptor: %s: volume %s requires one writable mount by %s", subject, m.Name, owner)
		}
		seen[m.Name] = true
	}
	if !required {
		return nil
	}
	return checkRequiredMounts(subject, owners, seen)
}

func checkRequiredMounts(subject string, owners map[string]string, seen map[string]bool) error {
	for volume, owner := range owners {
		if owner == subject && !seen[volume] {
			return fmt.Errorf("descriptor: %s: missing required volume %s", subject, volume)
		}
	}
	return nil
}

func checkDeclaredMounts(subject string, mounts []Mount, declared map[string]bool) error {
	targets := map[string]bool{}
	for _, m := range mounts {
		if !declared[m.Name] || !validMountTarget(m.Path) || targets[m.Path] {
			return fmt.Errorf("descriptor: %s: invalid volume mount %q at %q", subject, m.Name, m.Path)
		}
		targets[m.Path] = true
	}
	return nil
}

func validMountTarget(target string) bool {
	if !path.IsAbs(target) || path.Clean(target) != target || strings.ContainsAny(target, ":\\\r\n\x00") {
		return false
	}
	// The host engine socket is generated for spawn-controller by Compose.
	return target != "/var/run/docker.sock" && target != "/run/docker.sock"
}
