//go:build hhube2e

package channel

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/cmd/hubctl/operator"
	channelv1 "github.com/letya999/h-hub/contracts/channel/v1"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const cliTestSecretPrefix = "cli-fixture-"

func TestLocalOCIExecutorsUseReviewedTools(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.gitlab.read")
	secret := installCLITestSecret(t)
	importReferenceRecipe(t, "local-gitlab")
	f := newWorkspaceProof(t, "oci_"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use","workspace.read","workspace.write"]},"config":{"approvals":{"mode":"auto"}}}`)
	f.activate("platform", `{"tools":{"core":["files","local-gitlab"],"executors":{"local-gitlab":{"executor":"cli"}}},
		"grants":{"allow":["tools.use","workspace.read","workspace.write","gitlab.read"]}}`)
	base := f.activate("user", `{"grants":{"allow":["tools.use","workspace.read","workspace.write","gitlab.read"]}}`)
	t.Run("credential", func(t *testing.T) { checkCLITransport(t, f, base.Digest, secret) })
	checkOCIChannel(t, f, base.Digest)
	box, err := MockClient(t, f.scope.Owner, "ReadOutbox").ReadOutbox(t.Context(), channelv1.ReadOutboxReq{External: f.scope.Owner})
	if err != nil {
		t.Fatal(err)
	}
	inspected, err := json.Marshal(box.Messages)
	if err != nil || strings.Contains(string(inspected), secret) {
		t.Fatal("CLI credential present in channel data or channel check failed")
	}
}

func installCLITestSecret(t *testing.T) string {
	t.Helper()
	key, err := operator.Token("", "", "SetSecret", "credential-broker", "/etc/hhub/keys/operator.key")
	if err != nil {
		t.Fatal(err)
	}
	secret := cliTestSecretPrefix + Nonce
	broker := &cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(BrokerURL, key)}}
	if _, err := broker.SetSecret(t.Context(), cv1.SetSecretReq{Name: "cli-gitlab", Value: secret}); err != nil {
		t.Fatal(err)
	}
	return secret
}

func checkOCIChannel(t *testing.T, f *workspaceProof, base string) {
	t.Helper()
	marker := "oci-" + rand.Text()
	written := invokeOCIFixture(t, f, thv1.InvokeReq{Digest: base, Toolset: "files", Tool: "files_write",
		Arguments: json.RawMessage(`{"path":"files/` + marker + `","text":"mounted"}`)})
	if !bytes.Contains(written, []byte(`"ok":true`)) {
		t.Fatal("workspace fixture was not written")
	}
	f.activate("platform", `{"tools":{"core":["local-time","local-filesystem","local-gitlab","ownerreq"],
		"executors":{"local-time":{"executor":"mcp"},"local-filesystem":{"executor":"mcp"},"local-gitlab":{"executor":"cli"}}}}`)
	f.script("local-oci-time", []workspaceCheck{{"get_current_time", `{"timezone":"UTC"}`, "+00:00"}})
	f.script("local-oci-files", []workspaceCheck{{"list_directory", `{"path":"/workspace/files"}`, marker}})
	f.script("local-oci-gitlab", []workspaceCheck{{"gitlab_credential_check", "{}", `"exit_code":0`}})
	stale := f.activate("platform", `{"tools":{"core":["ownerreq","unreviewed-time"],
		"executors":{"unreviewed-time":{"executor":"mcp"}}}}`)
	checkOCIProjection(t, f, stale.Digest, "get_current_time", false)
	f.denyCall(stale.Digest, "unreviewed-time", "get_current_time", "cap.tools.use")
	reviewed := f.activate("platform", `{"tools":{"core":["ownerreq","local-time"],"executors":{"local-time":{"executor":"mcp"}}}}`)
	checkOCIProjection(t, f, reviewed.Digest, "get_current_time", true)
	out := invokeOCIFixture(t, f, thv1.InvokeReq{Digest: reviewed.Digest, Toolset: "local-time", Tool: "get_current_time", Arguments: json.RawMessage(`{"timezone":"UTC"}`)})
	if !bytes.Contains(out, []byte("+00:00")) {
		t.Fatal("reapproved time tool did not return UTC")
	}
	f.activate("platform", `{"tools":{"core":["ownerreq","local-gitlab"],"executors":{"local-gitlab":{"executor":"cli"}}}}`)
	act := f.activate("user", `{"grants":{"allow":["tools.use","workspace.read"]}}`)
	checkOCIProjection(t, f, act.Digest, "gitlab_credential_check", false)
	f.denyCall(act.Digest, "local-gitlab", "gitlab_credential_check", "cap.gitlab.read")
}

func probeClient(t *testing.T, f *workspaceProof, digest string) (thv1.Client, string) {
	t.Helper()
	run := rand.Text()
	token := MintRunToken(t, f.scope, rand.Text(), run, digest)
	return thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(ToolURL, token, thv1.ProjectionTimeout)}}, run
}

func invokeOCIFixture(t *testing.T, f *workspaceProof, req thv1.InvokeReq) json.RawMessage {
	t.Helper()
	c, run := probeClient(t, f, req.Digest)
	req.Run, req.Key = run, rand.Text()
	result, err := c.Invoke(t.Context(), req)
	if err != nil {
		t.Fatalf("call %s: %v", req.Tool, err)
	}
	return result.Result
}

func checkOCIProjection(t *testing.T, f *workspaceProof, digest, tool string, want bool) {
	t.Helper()
	c, run := probeClient(t, f, digest)
	p, err := c.Projection(t.Context(), thv1.ProjectionReq{Run: run, Digest: digest})
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, definition := range p.Core {
		seen[definition.Name] = true
	}
	if !seen["ask"] || seen[tool] != want {
		t.Fatalf("projection of %s: got %v want %v, owner request present=%v", tool, seen[tool], want, seen["ask"])
	}
}

func checkCLITransport(t *testing.T, f *workspaceProof, digest, secret string) {
	t.Helper()
	controller := WorkerControlClient(t)
	req := sv1.ClaimWorkerReq{Owner: f.scope.Owner, Space: f.scope.Space, Digest: digest, Profile: "local-gitlab", Key: rand.Text()}
	unknown := req
	unknown.Profile = "unregistered-oci"
	if _, err := controller.ClaimWorker(t.Context(), SignWorkerClaim(t, unknown)); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("claim unregistered OCI image: %v", err)
	}
	unknown.Profile = "local-time"
	if _, err := controller.ClaimWorker(t.Context(), unknown); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("claim unselected registered OCI image: %v", err)
	}
	var w sv1.ClaimWorkerResp
	testkit.Poll(t, 15*time.Second, 100*time.Millisecond, func() bool {
		var err error
		w, err = controller.ClaimWorker(t.Context(), SignWorkerClaim(t, req))
		return err == nil && w.Ready
	})
	id := strings.TrimSpace(string(DockerOutput(t, "ps", "-q", "--filter", "label=hhub.generation="+w.Generation)))
	inspect := DockerOutput(t, "inspect", id)
	if !bytes.Contains(inspect, []byte("/usr/bin/glab")) || bytes.Contains(inspect, []byte(secret)) {
		t.Fatal("Docker Inspect did not identify the reviewed CLI or exposed its credential")
	}
	var delivered wv1.CLICredential
	raw, readErr := ExecDocker(id, "cat", "/run/hhub/cli-credential")
	if readErr != nil || json.Unmarshal(raw, &delivered) != nil || delivered.Call != req.Key || delivered.Value != secret {
		t.Fatal("broker delivery did not contain the exact scoped test credential")
	}
	peer := wv1.NewHTTPClient(wv1.SocketPath(w.SocketSlot), w.Token, time.Minute)
	call := func(key string, args map[string]any) (wv1.ExecResp, error) {
		var out wv1.ExecResp
		err := peer.DoLimit(t.Context(), httpapi.Call{Method: http.MethodPost, Path: wv1.ExecPath,
			Key: key, Req: args, Resp: &out, Limit: wv1.MaxBody})
		return out, err
	}
	if _, err := call(req.Key, map[string]any{"argv": []string{"version"}}); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("undeclared CLI argument: %v", err)
	}
	if _, err := call("other-"+req.Key, map[string]any{}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("foreign call identity: %v", err)
	}
	result, err := call(req.Key, map[string]any{})
	if err != nil || result.Status != "exited" || result.ExitCode != 0 || result.Stdout != "" || result.Stderr != "" {
		t.Fatalf("credential-bearing glab: status=%q code=%d error=%v transport=%v", result.Status, result.ExitCode, err, errors.Unwrap(err))
	}
	if _, err := call(req.Key, map[string]any{}); err == nil {
		t.Fatal("CLI delivery reused")
	}
	if _, err := controller.WorkerLease(t.Context(), sv1.WorkerLeaseReq{Owner: req.Owner, Space: req.Space,
		Worker: w.Worker, Generation: w.Generation, Lease: w.Lease, Action: sv1.RetireWorkerLease}); err != nil {
		t.Fatal(err)
	}
}
