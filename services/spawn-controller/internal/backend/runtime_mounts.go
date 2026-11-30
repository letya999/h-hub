package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"path"
	"slices"
)

const runtimeMountLabel = "org.hhub.runtime.mounts"

type runtimeMounts struct {
	Session string
	Tmpfs   map[string]string
	Assets  map[string]string
}

func loadRuntimeMounts(d *Docker, ctx context.Context, image string) (runtimeMounts, error) {
	var out struct {
		Config struct{ Labels map[string]string }
	}
	if err := d.req(ctx, http.MethodGet, "/images/"+image+"/json", nil, &out); err != nil {
		return runtimeMounts{}, fmt.Errorf("inspect runtime adapter: %w", err)
	}
	return decodeRuntimeMounts(out.Config.Labels[runtimeMountLabel])
}

func decodeRuntimeMounts(raw string) (runtimeMounts, error) {
	var spec runtimeMounts
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return spec, fmt.Errorf("decode runtime mount manifest: %w", err)
	}
	if !validRuntimeMount(spec.Session) || len(spec.Tmpfs) == 0 || len(spec.Assets) == 0 {
		return spec, fmt.Errorf("incomplete runtime mount manifest")
	}
	for dst, options := range spec.Tmpfs {
		if !validRuntimeMount(dst) || options == "" || dst == spec.Session {
			return spec, fmt.Errorf("invalid runtime tmpfs destination %q", dst)
		}
	}
	return spec, spec.validateAssets()
}

func (spec runtimeMounts) validateAssets() error {
	for dst, src := range spec.Assets {
		if !validRuntimeMount(dst) || !fs.ValidPath(src) || src == "." || dst == spec.Session || spec.Tmpfs[dst] != "" {
			return fmt.Errorf("invalid runtime asset destination %q", dst)
		}
	}
	return nil
}

func validRuntimeMount(dst string) bool {
	return dst != "/" && path.IsAbs(dst) && path.Clean(dst) == dst
}

func (l Launch) adapterMounts() []mount {
	out := []mount{
		{Type: "volume", Source: sessionVolume(l.Network, l.Space), Target: l.mounts.Session},
		{Type: "image", Source: l.Adapter, Target: "/hhub-adapter", ReadOnly: true, ImageOptions: &mountPath{"svc"}},
	}
	for _, dst := range slices.Sorted(maps.Keys(l.mounts.Assets)) {
		out = append(out, mount{Type: "image", Source: l.Adapter, Target: dst, ReadOnly: true, ImageOptions: &mountPath{l.mounts.Assets[dst]}})
	}
	return append(out, mount{Type: "volume", Source: l.RenderVol, Target: "/etc/hhub/render", ReadOnly: true, VolumeOptions: &mountPath{l.ConfigDir}})
}
