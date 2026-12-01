//go:build hhube2e

package lifecycle

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestTerminalConfinementDeniesKernelOperations(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.terminal-hardening.landlock-confined", "adr.terminal-hardening.seccomp-confined", "adr.terminal-hardening.no-network")
	peer, _ := startProbeWorker(t)
	call := wv1.ExecReq{Argv: []string{"bash", "-ec", `export LC_ALL=C
	if cat /run/hhub/proof-sentinel; then exit 1; fi
	if (printf denied >/run/hhub/proof-write); then exit 1; fi
	exec /workspace/bin/terminal-proof`}, TimeoutMS: 8000}
	result := runWorkerProbe(t, peer, call)
	if result.ExitCode != 0 || result.Status != "exited" {
		t.Fatalf("confinement probe: %+v", result)
	}
	if !strings.Contains(result.Output, "kernel confinement verified") || strings.Count(result.Output, "Permission denied") != 2 {
		t.Fatalf("bash or compiled probe did not prove confinement: %+v", result)
	}
}

func TestTerminalOOMPreservesCellinitAndSibling(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.terminal-hardening.oom-priority")
	peer, container := startProbeWorker(t)
	sibling := startIdleShell(t, t.Context(), peer)
	writeWorker(t, t.Context(), peer, sibling, "export SIBLING=alive\n")
	before := oomKills(t, container)
	result := runWorkerProbe(t, peer, wv1.ExecReq{Argv: []string{"/workspace/bin/terminal-proof", "pressure"}, TimeoutMS: 8000})
	if result.Status != "exited" || result.ExitCode == 0 || result.TimedOut || oomKills(t, container) <= before {
		t.Fatalf("memory pressure did not kill the child: %+v", result)
	}
	output := writeWorker(t, t.Context(), peer, sibling, "printf 'sibling:%s\\n' \"$SIBLING\"\n")
	if !strings.Contains(output, "sibling:alive") {
		t.Fatalf("cellinit or its sibling session did not survive: %s", output)
	}
}

func oomKills(t *testing.T, container string) int64 {
	t.Helper()
	raw, err := ExecDocker(StackContainer("spawn-controller"), "cat", "/run/hhub-cgroup/docker/"+container+"/memory.events")
	if err != nil {
		t.Fatalf("read worker OOM events: %v %s", err, raw)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, " ")
		if key == "oom_kill" && ok {
			var count int64
			if _, err := fmt.Sscan(value, &count); err != nil {
				t.Fatal(err)
			}
			return count
		}
	}
	t.Fatal("worker OOM kill counter missing")
	return 0
}

func startProbeWorker(t *testing.T) (*httpapi.Client, string) {
	t.Helper()
	owner := "terminal-probe-" + rand.Text()
	space := createWorkerSpace(t, owner)
	client := WorkerControlClient(t)
	req := sv1.ClaimWorkerReq{Owner: owner, Space: space.ID, Digest: space.Digest,
		Profile: "terminal", Key: Idem("terminal-confinement")}
	first, err := client.ClaimWorker(t.Context(), SignWorkerClaim(t, req))
	if err != nil {
		t.Fatal(err)
	}
	ready := waitWorker(t, client, req, first)
	rows, err := testkit.NewDocker(t).List(t.Context(), "hhub.generation="+ready.Generation)
	if err != nil || len(rows) != 1 {
		t.Fatalf("worker generation found %d containers: %v", len(rows), err)
	}
	installConfinementProbe(t, rows[0].ID)
	return wv1.NewHTTPClient(wv1.SocketPath(ready.SocketSlot), ready.Token, 12*time.Second), rows[0].ID
}

func runWorkerProbe(t *testing.T, peer *httpapi.Client, call wv1.ExecReq) wv1.ExecResp {
	t.Helper()
	var result wv1.ExecResp
	err := peer.DoLimit(t.Context(), httpapi.Call{Method: http.MethodPost, Path: wv1.ExecPath,
		Req: call, Resp: &result, Key: Idem("terminal-confinement-probe"), Limit: wv1.MaxBody})
	if err != nil {
		t.Fatalf("confinement probe: %+v %v", result, err)
	}
	return result
}

func installConfinementProbe(t *testing.T, container string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "terminal-proof")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", path, "../../reference/terminalprobe")
	build.Env = append(build.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build confinement probe: %v %s", err, out)
	}
	binary, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer binary.Close() //nolint:errcheck // read-only input
	copy := exec.CommandContext(t.Context(), "docker", "exec", "-i", container, "sh", "-ec",
		"printf sentinel >/run/hhub/proof-sentinel; cat >/workspace/bin/terminal-proof; chmod 700 /workspace/bin/terminal-proof")
	copy.Stdin = binary
	if out, err := copy.CombinedOutput(); err != nil {
		t.Fatalf("install confinement probe: %v %s", err, out)
	}
}
