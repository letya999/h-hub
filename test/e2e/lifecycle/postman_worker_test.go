//go:build hhube2e

package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	mcpv1 "github.com/letya999/h-hub/contracts/worker/mcp"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/auth"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPostmanOCIUnsealsCredentialInCellinit(t *testing.T) {
	t.Parallel()
	const launch = `test -n "$POSTMAN_API_KEY" && test "$POSTMAN_API_KEY" != hhub-placeholder && exec "$@"`
	profile := wv1.Profile{Image: "docker.io/mcp/postman@sha256:bf54dae25b80658ce06b77443fe74ea8d008206c98ecfba74c7c960bc90a0590",
		Entrypoint: "/cellinit", Memory: 128 << 20, CPU: 500000000, PIDs: 256,
		OCI: &wv1.OCI{Executor: "mcp", Argv: []string{"/bin/sh", "-c", launch, "postman-proof", "/usr/local/bin/node", "dist/src/index.js"},
			WorkDir: "/app", Probe: true, Tools: map[string]string{"getWorkspaces": "connectors.manage"},
			CredentialEnv: "POSTMAN_API_KEY"}}
	ctx := t.Context()
	worker := claimPostmanFixtureWorker(t, &profile)
	secret := "hhub-secret-canary-" + rand.Text()
	transport := mcpv1.Worker{Slot: worker.SocketSlot, Token: worker.Token, Key: Idem("postman-worker-probe")}
	transport.Envelope = sealPostmanCredential(t, worker, "foreign-call", secret)
	if _, err := mcpv1.Probe(ctx, transport); err == nil {
		t.Fatal("cellinit accepted a credential for another call")
	}
	transport.Key = Idem("postman-worker-verified-probe")
	transport.Envelope = sealPostmanCredential(t, worker, transport.Key, secret)
	inventory, err := mcpv1.Probe(ctx, transport)
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := inventory.SchemasFor(profile.OCI.Tools)
	if err != nil || len(schemas) != 1 || len(schemas["getWorkspaces"]) == 0 {
		t.Fatalf("Postman worker projection did not keep just the reviewed tool: %v", err)
	}
	transport.Key = Idem("postman-worker-read")
	transport.Envelope = sealPostmanCredential(t, worker, transport.Key, secret)
	result, err := mcpv1.Call(ctx, transport, inventory.Digest, &mcp.CallToolParams{Name: "getWorkspaces", Arguments: map[string]any{}})
	out, encodeErr := json.Marshal(result)
	if err != nil || encodeErr != nil || strings.Contains(string(out), secret) {
		t.Fatalf("credentialed Postman call failed or reflected its credential: %v %v", err, encodeErr)
	}
}

func sealPostmanCredential(t *testing.T, worker sv1.ClaimWorkerResp, call, value string) string {
	t.Helper()
	if worker.Recipient == nil {
		t.Fatal("cellinit did not publish its recipient key")
	}
	key, err := auth.LoadPrivateKey("/etc/hhub/services/credential-broker/service.key")
	if err != nil {
		t.Fatal(err)
	}
	r := *worker.Recipient
	r.Call = call
	sealed, err := cv1.SealWorkerValue(key, r, value, time.Now().Add(time.Minute).Unix())
	if err != nil {
		t.Fatal(err)
	}
	return sealed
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
