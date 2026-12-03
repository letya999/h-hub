package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
)

func TestManagedVolumesStayInTheInstallation(t *testing.T) {
	t.Parallel()
	const invariant = "adr.orphan-janitor.installation-scope"
	testkit.Req(t, invariant)
	d := &Docker{network: "restore", hc: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/volumes" {
			t.Errorf("unexpected Docker path %s", r.URL.Path)
		}
		const raw = `{"Volumes":[
			{"Name":"primary-session-space-a-main","Labels":{"hhub.space":"space-a"}},
			{"Name":"restore-session-space-a-main","Labels":{"hhub.space":"space-a"}},
			{"Name":"restore-session-other-main","Labels":{"hhub.space":"space-a"}},
			{"Name":"restore-session-space-b-main","Labels":{}}
		]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})}}
	got, err := ManagedVolumes(t.Context(), d)
	if err != nil || !slices.Contains(got, ManagedVolume{"restore-session-space-a-main", "space-a"}) {
		t.Fatalf("restore volume was not discovered: %v (%v)", got, err)
	}
	testkit.Deny(t, invariant, len(got) == 1)
}

func TestContainerSpecsSeparateWorkspaceFromRender(t *testing.T) {
	t.Parallel()
	nodes := []WorkspaceMount{{Path: "/files", Subpath: "workspaces/space-1/files"}}
	runtime := runtimeSpec(Launch{RenderVol: "render", ConfigDir: "space-1/spec", WorkspaceVol: "workspace", Workspace: nodes})
	worker := workerSpec("hhub", WorkerLaunch{WorkspaceVol: "workspace", Workspace: nodes, Slot: 1})
	find := func(mounts []mount, target, volume, subpath string, readOnly bool) bool {
		return slices.ContainsFunc(mounts, func(m mount) bool {
			return m.Type == "volume" && m.Target == target && m.Source == volume && m.ReadOnly == readOnly &&
				m.VolumeOptions != nil && m.VolumeOptions.Subpath == subpath
		})
	}
	if !find(runtime.HostConfig.Mounts, "/etc/hhub/render", "render", "space-1/spec", true) {
		t.Fatalf("runtime config mount: %+v", runtime.HostConfig.Mounts)
	}
	for _, config := range []hostConfig{runtime.HostConfig, worker.HostConfig} {
		if !find(config.Mounts, "/workspace/files", "workspace", "workspaces/space-1/files", false) {
			t.Fatalf("workspace files mount: %+v", config.Mounts)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const runtimeMountFixture = `{"session":"/sessions","tmpfs":{"/scratch":"rw,nosuid"},"assets":{"/sessions/plugin":"plugin"}}`

func TestRuntimeMountManifestRefusesMissingAndRelativePaths(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", `{"session":"/sessions"}`, strings.ReplaceAll(runtimeMountFixture, "/scratch", "scratch")} {
		if _, err := decodeRuntimeMounts(raw); err == nil {
			t.Fatalf("unsafe manifest accepted: %s", raw)
		}
	}
}

func TestCreateAndStartRecoversCreatedContainer(t *testing.T) {
	t.Parallel()
	launch := Launch{Name: "hhub-run-1", Image: "upstream", Adapter: "adapter",
		UID: "1000:1000", Env: []string{"HHUB_SUB=harness-runtime"}, Network: "hhub",
		RenderVol: "render", ConfigDir: "space-1"}
	inspect := recoveredInspect(t, launch)
	created, started := 0, 0
	d := &Docker{network: "hhub", hc: &http.Client{Transport: recoveredTransport(inspect, &created, &started)}}
	id, err := d.CreateAndStart(context.Background(), launch)
	if err != nil || id != "existing-id" || created != 0 || started != 1 {
		t.Fatalf("replay: id=%q err=%v created=%d started=%d", id, err, created, started)
	}
	launch.Adapter = "unexpected-adapter"
	_, err = d.CreateAndStart(context.Background(), launch)
	if err == nil || started != 1 {
		t.Fatalf("mismatched intent started: err=%v started=%d", err, started)
	}
}

func recoveredTransport(inspect string, created, started *int) roundTripFunc {
	return func(r *http.Request) (*http.Response, error) {
		status, body := 200, `{}`
		switch r.URL.Path {
		case "/images/upstream/json":
			body = `{"Config":{"Env":[]}}`
		case "/images/adapter/json", "/images/unexpected-adapter/json":
			body = fmt.Sprintf(`{"Config":{"Labels":{"%s":%q}}}`, runtimeMountLabel, runtimeMountFixture)
		case "/containers/hhub-run-1/json":
			body = inspect
		case "/containers/existing-id/start":
			*started++
			status = 204
		case "/containers/create":
			*created++
			status = 409
		case "/volumes/create":
			status = 201
		default:
			return nil, fmt.Errorf("unexpected Docker request %s %s", r.Method, r.URL)
		}
		return dockerResponse(status, body), nil
	}
}

func recoveredInspect(t *testing.T, launch Launch) string {
	t.Helper()
	mounts, err := decodeRuntimeMounts(runtimeMountFixture)
	if err != nil {
		t.Fatal(err)
	}
	launch.mounts = mounts
	spec := runtimeSpec(launch)
	data, err := json.Marshal(map[string]any{
		"Id": "existing-id", "Config": spec, "HostConfig": spec.HostConfig,
		"NetworkSettings": map[string]any{"Networks": map[string]any{"hhub": struct{}{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRuntimeEnvMasksUpstreamImage(t *testing.T) {
	t.Parallel()
	got := runtimeEnv([]string{"HHUB_SUB=harness-runtime", "PATH=/usr/bin:/bin"},
		[]string{"PATH=/image", "PLAYWRIGHT_BROWSERS_PATH=/opt/hermes/tools", "CC=gcc"})
	want := []string{"HHUB_SUB=harness-runtime", "PATH=/usr/bin:/bin", "PLAYWRIGHT_BROWSERS_PATH", "CC"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("runtime env mismatch")
	}
}

func TestDockerRefusesForeignNetwork(t *testing.T) {
	t.Parallel()
	deletes := 0
	d := foreignNetworkDocker(&deletes)
	if _, _, err := d.Inspect(context.Background(), "live"); err == nil {
		t.Fatal("foreign container inspected as owned")
	}
	if err := d.Remove(context.Background(), "live"); err == nil || deletes != 0 {
		t.Fatalf("foreign container removed: err=%v deletes=%d", err, deletes)
	}
	rows, err := d.ManagedContainers(context.Background())
	if err != nil || len(rows) != 1 || rows[0].ID != "own" {
		t.Fatalf("janitor crossed installation network: %+v %v", rows, err)
	}
}

func foreignNetworkDocker(deletes *int) *Docker {
	return &Docker{network: "restore", hc: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, body := 200, `{}`
		switch r.URL.Path {
		case "/containers/live/json":
			body = `{"Id":"live","State":{"Running":true},"NetworkSettings":{"Networks":{"hhub":{}}}}`
		case "/containers/json":
			body = `[{"Id":"live","Names":["/hhub-rt-live"],"Labels":{"hhub.managed":"true","hhub.runtime":"hhub-rt-live"},"NetworkSettings":{"Networks":{"hhub":{}}}},{"Id":"own","Names":["/hhub-rt-own"],"Labels":{"hhub.managed":"true","hhub.runtime":"hhub-rt-own"},"NetworkSettings":{"Networks":{"restore":{}}}}]`
		case "/containers/live":
			*deletes++
			status = 204
		default:
			return nil, fmt.Errorf("unexpected Docker request %s %s", r.Method, r.URL)
		}
		return dockerResponse(status, body), nil
	})}}
}

func dockerResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status),
		Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
