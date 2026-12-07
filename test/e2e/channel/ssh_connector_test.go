//go:build hhube2e

package channel

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"golang.org/x/crypto/ssh"
)

const sshFixtureImage = "lscr.io/linuxserver/openssh-server@sha256:6e3ca2367a25ad4601ccc5170c283314bbe8ae3d472ede127a606a751cba5efb"

func TestReviewedSSHUsesUserKeyAtPinnedPeer(t *testing.T) {
	t.Parallel()
	const leaseScope = "adr.ssh-connector-key.scoped-lease"
	testkit.Req(t, "cap.ssh.exec", "adr.command-recipes.bounded-call", leaseScope)
	command, encoded := sshFixture(t)
	ref := "command:ssh-proof-" + Nonce + "@1"
	admin := operatorPackageClient(t)
	if _, err := admin.RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, SSH: &command}); err != nil {
		t.Fatal(err)
	}
	wrong := command
	wrong.HostKey, _ = sshProofKey(t)
	wrongRef := "command:ssh-untrusted-" + Nonce + "@1"
	if _, err := admin.RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: wrongRef, SSH: &wrong}); err != nil {
		t.Fatal(err)
	}
	f := newWorkspaceProof(t, "ssh-proof-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review","ssh.exec"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review","ssh.exec"]},"config":{"approvals":{"mode":"ask"}},"tools":{"connectors":["sshproof","wrongkey"]}}`)
	const tool = "conn_sshproof_read_label"
	reviewSSHFixture(t, f, sshProofReview{recipe: ref, target: "sshproof", digest: active.Digest, key: encoded})
	awaitMockFormTool(t, f, active.Digest, tool)
	f.script("approved-ssh-command", []workspaceCheck{{tool, `{"label":"reviewed ssh fixture"}`, "reviewed ssh fixture"}})
	foreign := newWorkspaceProof(t, "ssh-foreign-"+Nonce)
	foreign.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	foreign.activate("platform", `{"tools":{"core":["connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","ssh.exec"]}}`)
	foreignGrant := foreign.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","ssh.exec"]},"tools":{"connectors":["sshproof","wrongkey"]}}`)
	foreign.denyCall(foreignGrant.Digest, "connectors", tool, leaseScope)
	client, run := probeClient(t, f, active.Digest)
	_, err := invokeConnectorTool(t, client, run, active.Digest, tool, `{"label":"unexpected;parameter"}`)
	testkit.Deny(t, "adr.command-recipes.bounded-call", herrors.CodeOf(err) == herrors.CodeInvalid)
	reviewSSHFixture(t, f, sshProofReview{recipe: wrongRef, target: "wrongkey", digest: active.Digest, key: encoded})
	f.wait("the credentials were refused")
	checkConnectorProjection(t, f, active.Digest, "conn_wrongkey_read_label", false)
	revoked := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use"]},"tools":{"connectors":["sshproof","wrongkey"]}}`)
	f.denyCall(revoked.Digest, "connectors", tool, "cap.ssh.exec")
	f.denyCall(revoked.Digest, "connectors", tool, leaseScope)
}

type sshProofReview struct{ recipe, target, digest, key string }

func reviewSSHFixture(t *testing.T, f *workspaceProof, in sshProofReview) {
	t.Helper()
	call := workspaceCall{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":%q}`, in.recipe, in.target)}
	input := f.load("ssh-review-"+in.target, []workspaceStep{{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "SSH review pending"}})
	f.inject("ssh-review-"+in.target, input, 0)
	f.wait("Connect " + in.target + " to this SSH peer?")
	f.inject("ssh-accept-"+in.target, "1", f.cursor)
	link := awaitMockForm(t, f)
	tool := thv1.ConnectorToolName(in.target, "read_label")
	checkConnectorProjection(t, f, in.digest, tool, false)
	client, run := probeClient(t, f, in.digest)
	_, err := invokeConnectorTool(t, client, run, in.digest, tool, `{"label":"unavailable without key"}`)
	testkit.Deny(t, "cap.ssh.exec", herrors.CodeOf(err) == herrors.CodeForbidden)
	submitMockForm(t, link, "http://"+link.Host, map[string]string{ev1.SSHPrivateKeyField: in.key}, 204)
}

func sshFixture(t *testing.T) (ev1.SSHCommand, string) {
	t.Helper()
	public, private := sshProofKey(t)
	name := "hhub-ssh-proof-" + Nonce
	DockerOutput(t, "run", "--detach", "--rm", "--name", name, "--network", StackName(),
		"--network-alias", "ssh-proof", "--cpus", "0.5", "--memory", "128m", "--pids-limit", "128",
		"--env", "USER_NAME=proof", "--env", "LISTEN_PORT=2222",
		"--env", "PASSWORD_ACCESS=false", "--env", "PUBLIC_KEY="+public, sshFixtureImage)
	t.Cleanup(func() { DockerOutput(t, "stop", name) })
	var pin string
	testkit.Poll(t, 30*time.Second, 250*time.Millisecond, func() bool {
		out, err := ExecDocker(name, "cat", "/config/ssh_host_keys/ssh_host_ed25519_key.pub")
		key, _, _, _, parseErr := ssh.ParseAuthorizedKey(out)
		if err != nil || parseErr != nil {
			return false
		}
		pin = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		return true
	})
	return ev1.SSHCommand{Host: "ssh-proof", Port: 2222, User: "proof", HostKey: pin, Tool: "read_label", Probe: json.RawMessage(`{"label":"probe"}`),
		Launch: wv1.CommandTemplate{Argv: []string{"/bin/echo", "{label}"}, TimeoutMillis: 8000, OutputBytes: 1024,
			Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["label"],"properties":{"label":{"type":"string","pattern":"^[a-z ]+$"}}}`)}}, private
}

func sshProofKey(t *testing.T) (string, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	private, err := ssh.MarshalPrivateKey(key, "hhub-fixture")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))), base64.StdEncoding.EncodeToString(pem.EncodeToMemory(private))
}
