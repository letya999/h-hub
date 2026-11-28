package config

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Storage contains the declared render and workspace volume mounts.
type Storage struct {
	Render, Workspace, Projections VolumeMount
	RequireTransfer                bool
}

// VolumeMount names a Docker volume and its local mount point.
type VolumeMount struct {
	Volume, Path string
}

var volumeMountPattern = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.-]*):(/[^:\\\x00]+)$`)

func parseStorage(raw string) (Storage, error) {
	var out Storage
	pairs := strings.Fields(raw)
	if len(pairs) != 2 {
		return out, fmt.Errorf("HHUB_STORAGE requires render and workspace volume:path pairs")
	}
	render, renderErr := parseVolumeMount(pairs[0])
	workspace, workspaceErr := parseVolumeMount(pairs[1])
	if err := errors.Join(renderErr, workspaceErr); err != nil {
		return out, err
	}
	if render.Volume == workspace.Volume || pathsOverlap(render.Path, workspace.Path) {
		return out, fmt.Errorf("HHUB_STORAGE requires separate volumes and mount paths")
	}
	return Storage{Render: render, Workspace: workspace}, nil
}

func (storage *Storage) setProjections(raw string) error {
	mount, err := parseVolumeMount(raw)
	if err != nil {
		return err
	}
	for _, other := range []VolumeMount{storage.Render, storage.Workspace} {
		if mount.Volume == other.Volume || pathsOverlap(mount.Path, other.Path) {
			return fmt.Errorf("HHUB_SKILL_PROJECTIONS requires independent storage")
		}
	}
	storage.Projections = mount
	return nil
}

func parseVolumeMount(pair string) (VolumeMount, error) {
	parts := volumeMountPattern.FindStringSubmatch(pair)
	if parts == nil || path.Clean(parts[2]) != parts[2] {
		return VolumeMount{}, fmt.Errorf("HHUB_STORAGE contains an invalid volume:path pair")
	}
	return VolumeMount{Volume: parts[1], Path: parts[2]}, nil
}

func pathsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
