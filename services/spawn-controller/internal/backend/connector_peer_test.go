package backend

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestWorkerPeerLaunchUsesDeclaredPlaceholder(t *testing.T) {
	t.Parallel()
	launch := WorkerLaunch{WorkspaceVol: "workspace", Slot: 1, Profile: wv1.Profile{
		Entrypoint: "/cellinit",
		OCI:        &wv1.OCI{Executor: "mcp", Argv: []string{"/app/mcp", "--stdio"}, PeerEnv: "EXAMPLE_ACCESS_KEY"},
	}}
	spec := workerSpec("hhub", launch)
	if want := []string{"/cellinit", "mcp-peer", "EXAMPLE_ACCESS_KEY", "/app/mcp", "--stdio"}; !slices.Equal(spec.Entrypoint, want) {
		t.Fatalf("unexpected peer entrypoint %q", spec.Entrypoint)
	}
	if spec.HostConfig.NetworkMode != "none" || !slices.Equal(spec.Env, []string{"PATH=/usr/local/bin:/usr/bin:/bin"}) {
		t.Fatal("peer launch unexpectedly changed network isolation or Docker environment")
	}
	if spec.WorkingDir != "/workspace" {
		t.Fatalf("default worker directory changed: %q", spec.WorkingDir)
	}
	launch.Profile.OCI.WorkDir = "/app"
	if got := workerSpec("hhub", launch).WorkingDir; got != "/app" {
		t.Fatalf("published working directory was lost: %q", got)
	}
	launch.Profile.OCI.PeerURLEnv = "EXAMPLE_API_BASE"
	launch.Profile.OCI.PeerEnv = "EXAMPLE_ACCESS_KEY,EXAMPLE_APP_KEY"
	withURL := workerSpec("hhub", launch)
	want := []string{"/cellinit", "mcp-peer-url", "EXAMPLE_ACCESS_KEY,EXAMPLE_APP_KEY", "EXAMPLE_API_BASE", "/app/mcp", "--stdio"}
	if !slices.Equal(withURL.Entrypoint, want) || !slices.Equal(withURL.Env, spec.Env) {
		t.Fatal("bridge URL variable changed the Docker environment or lost its launch binding")
	}
}

func TestWorkerLeaseLaunchJoinsTheSpaceNetwork(t *testing.T) {
	t.Parallel()
	launch := WorkerLaunch{WorkspaceVol: "workspace", Slot: 1, Profile: wv1.Profile{
		Entrypoint: "/cellinit",
		OCI:        &wv1.OCI{Executor: "mcp", Argv: []string{"/app/mcp", "--stdio"}, ProxyLease: "hhub_connector-egress.payload.sig"},
	}}
	spec := workerSpec("hhub-space", launch)
	if spec.HostConfig.NetworkMode != "hhub-space" {
		t.Fatalf("a leased connector did not join the space network: %q", spec.HostConfig.NetworkMode)
	}
	proxy := "http://lease:hhub_connector-egress.payload.sig@egress-gateway:9080"
	for _, pair := range []string{"HTTPS_PROXY=" + proxy, "https_proxy=" + proxy, "HTTP_PROXY=" + proxy, "http_proxy=" + proxy, "NODE_USE_ENV_PROXY=1"} {
		if !slices.Contains(spec.Env, pair) {
			t.Fatalf("leased worker misses %q in %q", pair, spec.Env)
		}
	}
	launch.Profile.OCI.ProxyLease = ""
	if spec := workerSpec("hhub-space", launch); spec.HostConfig.NetworkMode != "none" {
		t.Fatalf("an unleased connector left isolation: %q", spec.HostConfig.NetworkMode)
	}
}

func TestWorkerExecCanInspectExitWhenOutputStaysOpen(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "docker.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	done := make(chan struct{})
	finished := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
		<-finished
	})
	go func() {
		defer close(finished)
		conn, err := listener.Accept()
		if err != nil {
			result <- err
			return
		}
		defer func() {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		}()
		err = mockOpenExecStream(conn)
		result <- err
		<-done
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 750*time.Millisecond)
	defer cancel()
	if err := writeExec(&Docker{sock: path}, ctx, "exec-id", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func mockOpenExecStream(conn net.Conn) error {
	reader := bufio.NewReader(conn)
	req, err := http.ReadRequest(reader)
	if err != nil {
		return fmt.Errorf("read exec request: %w", err)
	}
	if _, err := io.Copy(io.Discard, req.Body); err != nil {
		return fmt.Errorf("read exec request body: %w", err)
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n"); err != nil {
		return fmt.Errorf("write exec upgrade: %w", err)
	}
	payload, err := io.ReadAll(reader)
	if err != nil {
		return fmt.Errorf("read exec input: %w", err)
	}
	if string(payload) != "fixture" {
		return fmt.Errorf("unexpected exec input %q", payload)
	}
	return nil
}

func TestWorkerReopensSameIntentWithImageEnvironment(t *testing.T) {
	t.Parallel()
	image := "sha256:" + strings.Repeat("a", 64)
	launch := WorkerLaunch{Ref: WorkerRef{Key: "worker-key", Generation: "generation"}, WorkspaceVol: "workspace", Slot: 1,
		Profile: wv1.Profile{Image: image, Entrypoint: "/cellinit", Memory: 1, CPU: 1, PIDs: 1}}
	config := workerSpec("hhub", launch)
	config.Env = append(config.Env, "SSL_CERT_FILE")
	inspect, err := json.Marshal(map[string]any{
		"Id": "existing-worker", "Config": config, "HostConfig": config.HostConfig, "State": map[string]bool{"Running": true},
		"NetworkSettings": map[string]any{"Networks": map[string]any{"none": struct{}{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	d := &Docker{network: "hhub", hc: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/images/" + image + "/json":
			return dockerResponse(200, `{"Config":{"Env":["PATH=/image","SSL_CERT_FILE=/image/certs"]}}`), nil
		case "/containers/" + workerName("hhub", launch.Ref.Key) + "/json":
			return dockerResponse(200, string(inspect)), nil
		default:
			return nil, fmt.Errorf("unexpected Docker operation %s %s", r.Method, r.URL.Path)
		}
	})}}
	id, err := d.CreateAndStartWorker(t.Context(), launch)
	if err != nil || id != "existing-worker" {
		t.Fatalf("existing generation could not be reused: %q %v", id, err)
	}
}

func TestWorkerOnlySelectsReviewedImageEnvironment(t *testing.T) {
	t.Parallel()
	const invariant = "adr.mcp-inventory-admission.review-boundary"
	testkit.Req(t, invariant)
	oci := wv1.OCI{Executor: "mcp", Argv: []string{"/program"}, PeerEnv: "API_KEY", Environment: []string{"APP_REGION"}}
	image := []string{"APP_REGION=fixture-region", "API_KEY=fixture-image-default", "HOST_FIXTURE=from-image", "PATH=/image"}
	spec := createReq{Env: []string{"PATH=/usr/local/bin:/usr/bin:/bin"}}
	if err := selectMCPEnvironment(&spec, oci, image, "/cellinit"); err != nil {
		t.Fatal(err)
	}
	env := runtimeEnv(spec.Env, image)
	want := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "APP_REGION=fixture-region", "API_KEY", "HOST_FIXTURE"}
	testkit.Deny(t, invariant, slices.Equal(env, want) && spec.Entrypoint[1] == "mcp-reviewed")
	oci.Environment = []string{"API_KEY"}
	testkit.Deny(t, invariant, selectMCPEnvironment(&spec, oci, image, "/cellinit") != nil)
	oci.Environment = []string{"MISSING_KEY"}
	testkit.Deny(t, invariant, selectMCPEnvironment(&spec, oci, image, "/cellinit") != nil)
}
