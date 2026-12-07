package backend

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

type approvalEngine struct {
	name, digest, ref, id, created string
	pulls                          int
}

func (e *approvalEngine) image(r *http.Request) (*http.Response, error) {
	switch r.URL.Path {
	case "/images/" + e.name + ":latest/json":
		return dockerResponse(200, `{"Id":"`+e.id+`"}`), nil
	case "/images/" + e.ref + "/json":
		if e.pulls == 0 {
			return dockerResponse(404, `{}`), nil
		}
		return dockerResponse(200, `{"Id":"`+e.id+`"}`), nil
	case "/images/" + e.id + "/json":
		return dockerResponse(200, `{"Id":"`+e.id+`","Config":{"Env":["PATH=/image","SSL_CERT_FILE=/image/certs"]}}`), nil
	case "/images/create":
		if r.Method != http.MethodPost || r.URL.Query().Get("fromImage") != e.name || r.URL.Query().Get("tag") != e.digest {
			return nil, fmt.Errorf("unapproved registry request %s %s", r.Method, r.URL)
		}
		e.pulls++
		return dockerResponse(200, `{"status":"complete"}`), nil
	}
	return nil, fmt.Errorf("unexpected image request %s", r.URL)
}

func (e *approvalEngine) RoundTrip(r *http.Request) (*http.Response, error) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/images/"):
		return e.image(r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/containers/"):
		return dockerResponse(404, `{}`), nil
	case r.Method == http.MethodPost && r.URL.Path == "/containers/create":
		var req createReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, fmt.Errorf("decode launch: %w", err)
		}
		e.created = req.Image
		return dockerResponse(201, `{"Id":"worker-id"}`), nil
	case r.Method == http.MethodPost && r.URL.Path == "/containers/worker-id/start":
		return dockerResponse(204, ""), nil
	}
	return nil, fmt.Errorf("unexpected engine access %s %s", r.Method, r.URL)
}

func TestApprovedImagePulledAtActivationAndClaimedByContentID(t *testing.T) {
	t.Parallel()
	e := &approvalEngine{name: "registry.example/approved/time", digest: "sha256:" + strings.Repeat("a", 64), id: "sha256:" + strings.Repeat("b", 64)}
	e.ref = e.name + "@" + e.digest
	d := &Docker{network: "test", hc: &http.Client{Transport: e}}
	p := wv1.Profile{Image: e.ref, Entrypoint: "/cellinit", OCI: &wv1.OCI{Executor: "mcp"}, CPU: 1, PIDs: 8, Memory: 1000}
	active, err := d.ActivateWorkerProfiles(t.Context(), wv1.Policy{Profiles: map[string]wv1.Profile{"time": p}})
	if err != nil || e.pulls != 1 || active.Profiles["time"].Image != e.id {
		t.Fatalf("cold activation: pulls=%d err=%v", e.pulls, err)
	}
	l := WorkerLaunch{Profile: active.Profiles["time"], Ref: WorkerRef{Key: "local", Generation: "one"},
		Adapter: e.id, Slot: 1, WorkspaceVol: "workspace"}
	if _, err := d.CreateAndStartWorker(t.Context(), l); err != nil || e.created != e.id || e.pulls != 1 {
		t.Fatalf("offline claim: created=%q pulls=%d err=%v", e.created, e.pulls, err)
	}
	if _, err := d.ActivateOCI(t.Context(), e.name+":latest"); err == nil || e.pulls != 1 {
		t.Fatalf("mutable reference: pulls=%d err=%v", e.pulls, err)
	}
}
