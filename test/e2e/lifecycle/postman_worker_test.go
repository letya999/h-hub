//go:build hhube2e

package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	mcpv1 "github.com/letya999/h-hub/contracts/worker/mcp"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPostmanOCIReadsThroughItsLoopback(t *testing.T) {
	t.Parallel()
	const launch = `test "$HHUB_FIXTURE_KEY" = hhub-placeholder && test "$POSTMAN_API_KEY" = hhub-placeholder && exec "$@"`
	profile := wv1.Profile{Image: "docker.io/mcp/postman@sha256:bf54dae25b80658ce06b77443fe74ea8d008206c98ecfba74c7c960bc90a0590",
		Entrypoint: "/cellinit", Memory: 128 << 20, CPU: 500000000, PIDs: 256,
		OCI: &wv1.OCI{Executor: "mcp", Argv: []string{"/bin/sh", "-c", launch, "postman-proof", "/usr/local/bin/node", "dist/src/index.js"},
			WorkDir: "/app", Probe: true, Tools: map[string]string{"getWorkspaces": "connectors.manage"},
			PeerEnv: "HHUB_FIXTURE_KEY,POSTMAN_API_KEY", PeerURLEnv: "POSTMAN_API_BASE_URL"}}
	ctx := t.Context()
	worker := claimPostmanFixtureWorker(t, &profile)
	transport := mcpv1.Worker{Slot: worker.SocketSlot, Token: worker.Token, Key: Idem("postman-worker-probe")}
	inventory, err := mcpv1.Probe(ctx, transport)
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := inventory.SchemasFor(profile.OCI.Tools)
	if err != nil || len(schemas) != 1 || len(schemas["getWorkspaces"]) == 0 {
		t.Fatalf("Postman worker projection did not keep just the reviewed tool: %v", err)
	}
	transport.Key = Idem("postman-worker-read")
	bridge, err := ev1.OpenWorkerBridge(ctx, ev1.WorkerBridge{Slot: worker.SocketSlot, Key: transport.Key}, fixturePostmanRead, func(err error) {
		t.Error(err)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close() //nolint:errcheck // close the test bridge
	result, err := mcpv1.Call(ctx, transport, inventory.Digest, &mcp.CallToolParams{Name: "getWorkspaces", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil || result.IsError || !strings.Contains(string(raw), "hhub-postman-fixture") {
		t.Fatalf("pinned Postman worker did not read the fixture: %v", err)
	}
}

func claimPostmanFixtureWorker(t *testing.T, profile *wv1.Profile) sv1.ClaimWorkerResp {
	t.Helper()
	space := createWorkerSpace(t, "alice")
	client := WorkerControlClientWithTimeout(t, 2*time.Minute)
	req := sv1.ClaimWorkerReq{Owner: "alice", Space: space.ID, Digest: space.Digest, Profile: "connector",
		Key: Idem("postman-worker-claim"), Launch: profile, Scope: "connector/" + strings.ToLower(rand.Text())}
	if err := client.PinWorkerImage(t.Context(), SignWorkerRequest(t, req, sv1.PinWorkerImageOp)); err != nil {
		t.Fatal(err)
	}
	ready, err := sv1.ClaimRetryableWorker(t.Context(), client, SignWorkerClaim(t, req), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := client.WorkerLease(ctx, sv1.WorkerLeaseReq{Owner: req.Owner, Space: req.Space, Worker: ready.Worker,
			Generation: ready.Generation, Lease: ready.Lease, Action: sv1.RetireWorkerLease}); err != nil {
			t.Error(err)
		}
	})
	return ready
}

func fixturePostmanRead(_ context.Context, path, query string) (ev1.ConnectorReadResp, error) {
	if path != "/workspaces" || query != "limit=100" {
		return ev1.ConnectorReadResp{}, fmt.Errorf("unexpected fixture request: %s?%s", path, query)
	}
	return ev1.ConnectorReadResp{Status: http.StatusOK, Body: json.RawMessage(
		`{"workspaces":[{"id":"c8def27a-08f3-4dcd-9f3a-e404fe9c47b3","name":"hhub-postman-fixture","type":"personal"}]}`)}, nil
}
