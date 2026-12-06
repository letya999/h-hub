//go:build hhube2e

package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	mcpv1 "github.com/letya999/h-hub/contracts/worker/mcp"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPostmanOCIDeliversCredentialThroughSlotFile(t *testing.T) {
	t.Parallel()
	const launch = `test -n "$POSTMAN_API_KEY" && test "$POSTMAN_API_KEY" != hhub-placeholder && exec "$@"`
	profile := wv1.Profile{Image: "docker.io/mcp/postman@sha256:bf54dae25b80658ce06b77443fe74ea8d008206c98ecfba74c7c960bc90a0590",
		Entrypoint: "/cellinit", Memory: 128 << 20, CPU: 500000000, PIDs: 256,
		OCI: &wv1.OCI{Executor: "mcp", Argv: []string{"/bin/sh", "-c", launch, "postman-proof", "/usr/local/bin/node", "dist/src/index.js"},
			WorkDir: "/app", Probe: true, Tools: map[string]string{"getWorkspaces": "connectors.manage"},
			PeerEnv: "POSTMAN_API_KEY"}}
	ctx := t.Context()
	worker := claimPostmanFixtureWorker(t, &profile)
	// The connector environment arrives through the slot credential file,
	// exactly as tool-hub delivers it for a leased connector: the worker
	// profile, the intent rows and the logs never carry the value. Every
	// spawn needs it, the inventory probe included.
	secret := "hhub-secret-canary-" + rand.Text()
	file := wv1.CredentialEnvFile(wv1.SocketPath(worker.SocketSlot))
	rawSecret, err := json.Marshal(map[string]string{"POSTMAN_API_KEY": secret})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, rawSecret, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file) //nolint:errcheck // the test cleans its own delivery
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
	result, err := mcpv1.Call(ctx, transport, inventory.Digest, &mcp.CallToolParams{Name: "getWorkspaces", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), secret) {
		t.Fatal("the connector credential appeared in the tool result")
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
