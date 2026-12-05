package backend

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

// WorkerLaunch contains controller-derived paths and a locally approved image.
type WorkerLaunch struct {
	Ref          WorkerRef
	Profile      wv1.Profile
	Adapter      string
	WorkspaceVol string
	Workspace    []WorkspaceMount
	Slot         int
}

var imageID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ActivateWorkerProfiles resolves installed images once when the controller starts.
func (d *Docker) ActivateWorkerProfiles(ctx context.Context, policy wv1.Policy) (wv1.Policy, error) {
	active := wv1.Policy{Limits: policy.Limits, Profiles: make(map[string]wv1.Profile, len(policy.Profiles))}
	for name, p := range policy.Profiles {
		resolve := d.ImageID
		if p.OCI != nil {
			resolve = d.ActivateOCI
		}
		id, err := resolve(ctx, p.Image)
		if err != nil {
			return wv1.Policy{}, fmt.Errorf("activate worker profile %s: %w", name, err)
		}
		if !imageID.MatchString(id) {
			return wv1.Policy{}, fmt.Errorf("worker profile %s has no installed image ID", name)
		}
		p.Image = id
		active.Profiles[name] = p
	}
	return active, nil
}

// CreateAndStartWorker launches the registered generation under its stable name.
func (d *Docker) CreateAndStartWorker(ctx context.Context, l WorkerLaunch) (string, error) {
	if d.network == "" || l.Ref.Key == "" || l.Ref.Generation == "" || !validWorkerResources(l) {
		return "", fmt.Errorf("invalid worker launch specification")
	}
	spec := workerSpec(d.network, l)
	if oci := l.Profile.OCI; oci != nil && oci.Command != nil {
		program, err := json.Marshal(wv1.CLIProgram{Command: *oci.Command, Peer: oci.PeerBinding()})
		if err != nil {
			return "", fmt.Errorf("encode reviewed CLI worker command: %w", err)
		}
		spec.Entrypoint = []string{l.Profile.Entrypoint, "cli-reviewed", string(program)}
	}
	var image struct{ Config struct{ Env []string } }
	if err := d.req(ctx, http.MethodGet, "/images/"+l.Profile.Image+"/json", nil, &image); err != nil {
		return "", fmt.Errorf("inspect pinned worker image: %w", err)
	}
	if oci := l.Profile.OCI; oci != nil && len(oci.Environment) > 0 {
		if err := selectMCPEnvironment(&spec, *oci, image.Config.Env, l.Profile.Entrypoint); err != nil {
			return "", err
		}
	}
	spec.Env = runtimeEnv(spec.Env, image.Config.Env)
	return d.ensureStarted(ctx, workerName(d.network, l.Ref.Key), spec)
}

func selectMCPEnvironment(spec *createReq, oci wv1.OCI, imageEnv []string, entrypoint string) error {
	program := wv1.MCPProgram{Argv: oci.Argv, Peer: oci.PeerBinding(), Environment: oci.Environment}
	if oci.Executor != "mcp" || !program.Valid() {
		return fmt.Errorf("invalid reviewed STDIO environment")
	}
	env, err := wv1.MCPEnvironment(program.Environment, imageEnv)
	if err != nil {
		return fmt.Errorf("select reviewed image environment: %w", err)
	}
	spec.Env = append(spec.Env, env...)
	raw, err := json.Marshal(program)
	if err != nil {
		return fmt.Errorf("encode reviewed STDIO command: %w", err)
	}
	spec.Entrypoint = []string{entrypoint, "mcp-reviewed", string(raw)}
	return nil
}

// applyProxyLease connects a leased connector to the space network: its only
// outbound path is the egress proxy the lease authorizes. Without a lease the
// worker keeps no route anywhere, exactly as before.
func applyProxyLease(spec *createReq, oci *wv1.OCI, network string) {
	if oci.ProxyLease == "" {
		return
	}
	spec.HostConfig.NetworkMode = network
	proxy := "http://lease:" + oci.ProxyLease + "@egress-gateway:9080"
	spec.Env = append(spec.Env, "HTTPS_PROXY="+proxy, "https_proxy="+proxy,
		"HTTP_PROXY="+proxy, "http_proxy="+proxy, "NODE_USE_ENV_PROXY=1")
}

func validWorkerResources(l WorkerLaunch) bool {
	p := l.Profile
	if p.OCI != nil && !imageID.MatchString(l.Adapter) {
		return false
	}
	return imageID.MatchString(p.Image) && p.Entrypoint != "" && l.WorkspaceVol != "" &&
		l.Slot > 0 && p.Memory > 0 && p.CPU > 0 && p.PIDs > 0
}

func workerSpec(installation string, l WorkerLaunch) createReq {
	spec := createReq{
		Image:       l.Profile.Image,
		User:        "65534:65534",
		Env:         []string{"PATH=/usr/local/bin:/usr/bin:/bin"},
		Entrypoint:  []string{l.Profile.Entrypoint},
		Labels:      workerLabels(installation, l.Ref),
		Healthcheck: healthCheck{Test: []string{"NONE"}},
		HostConfig: hostConfig{
			NetworkMode:    "none",
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges"},
			Memory:         l.Profile.Memory,
			NanoCPUs:       l.Profile.CPU,
			PidsLimit:      l.Profile.PIDs,
			Tmpfs: map[string]string{
				"/tmp":           "rw,exec,nosuid,nodev,uid=65534,gid=65534,mode=0700,size=256m",
				"/cache":         "rw,exec,nosuid,nodev,uid=65534,gid=65534,mode=0700,size=256m",
				"/run/hhub":      "rw,noexec,nosuid,nodev,uid=65534,gid=65534,mode=0700,size=1m",
				"/workspace/bin": "rw,exec,nosuid,nodev,uid=65534,gid=65534,mode=0700,size=64m",
			},
			Mounts: append(workspaceMounts(l.WorkspaceVol, l.Workspace), mount{Type: "volume",
				Source: wv1.SocketVolume(installation), Target: path.Dir(wv1.WorkerSocket),
				VolumeOptions: &mountPath{Subpath: wv1.SlotDirectory(l.Slot)}}),
		},
	}
	if recipe := l.Profile.OCI; recipe != nil {
		spec.WorkingDir = cmp.Or(recipe.WorkDir, "/workspace")
		applyProxyLease(&spec, recipe, installation)
		prefix := []string{l.Profile.Entrypoint, recipe.Executor}
		if recipe.PeerEnv != "" {
			prefix = []string{l.Profile.Entrypoint, "mcp-peer", recipe.PeerEnv}
		}
		if recipe.PeerURLEnv != "" {
			prefix = []string{l.Profile.Entrypoint, "mcp-peer-url", recipe.PeerEnv, recipe.PeerURLEnv}
		}
		if recipe.PeerFileEnv != "" {
			prefix = []string{l.Profile.Entrypoint, "mcp-peer-file", recipe.PeerEnv, recipe.PeerURLEnv, recipe.PeerFileEnv, recipe.PeerJSONKey}
		}
		spec.Entrypoint = append(prefix, recipe.Argv...)
		spec.HostConfig.Mounts = append(spec.HostConfig.Mounts, mount{Type: "image", Source: l.Adapter,
			Target: "/cellinit", ReadOnly: true, ImageOptions: &mountPath{Subpath: "cellinit"}})
	}
	return spec
}
