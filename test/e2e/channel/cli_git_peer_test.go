//go:build hhube2e

package channel

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const gitCLIImage = "docker.io/alpine/git@sha256:b0f8f1fe681f50e35fd4e80052035d04e0c5908fda57a11b08e645aeaaebfc62"
const gitHTTPImage = "docker.io/library/nginx@sha256:fed7e14be83cbd2661a75cdc5b872d936cf155d46c327084d30b8df19ae88d72"
const gitPeerHost = "git-http-proof"
const gitPeerOrigin = "https://" + gitPeerHost + ".mcp.hhub.invalid"

func TestReviewedCLIReadsGitThroughApprovedPeer(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.command-recipes.bounded-call", "sys.recipe-hosts",
		"adr.oci-credential-egress.token-at-peer", "adr.credential-application.approved-recipient", credentialCanaryProof)
	want, upstream := startGitHTTPFixture(t)
	secret := "hhub-secret-canary-" + rand.Text()
	peer := serveGitPeer(t, upstream, secret)
	f := newWorkspaceProof(t, gitPeerHost+"-"+Nonce)
	finish := watchCredentialCanary(f, []string{secret})
	ref := "command:git-http-" + Nonce + "@1"
	draft := gitCLIRecipe()
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &draft}); err != nil {
		t.Fatal(err)
	}
	digest := connectGitCLI(t, f, ref, map[string]string{"api_key": secret})
	const tool = "conn_gitproof_read_refs"
	f.script("read-git-refs", []workspaceCheck{{tool, `{"repo":"reviewed"}`, want}})
	observation := peer.seen.Load()
	if observation < 2 {
		t.Fatal("the pinned peer did not receive the verified credential for the command")
	}
	client, run := connectorRunClient(t, f, digest)
	raw, err := invokeConnectorTool(t, client, run, digest, tool, `{"repo":"outside"}`)
	var out wv1.ExecResp
	if err != nil || json.Unmarshal(raw, &out) != nil || out.ExitCode == 0 || strings.Contains(string(raw), secret) {
		t.Fatalf("unexpected result from an undeclared Git repository: %v", err)
	}
	testkit.Deny(t, "adr.oci-credential-egress.token-at-peer", !strings.Contains(string(raw), secret))
	checkConnectorEgressLeaseRefused(t, f, digest, peer)
	observation = peer.seen.Load()
	peer.reflect.Store(true)
	raw, err = invokeConnectorTool(t, client, run, digest, tool, `{"repo":"reviewed"}`)
	testkit.Deny(t, "adr.credential-application.approved-recipient", err == nil && json.Unmarshal(raw, &out) == nil &&
		out.ExitCode != 0 && peer.seen.Load() > observation && !strings.Contains(string(raw), secret))
	assertFormCanary(t, f, map[string]string{"api_key": secret})
	finish()
}

// checkConnectorEgressLeaseRefused proves the lease host boundary end to end:
// the connector follows a redirect like any client, the proxy refuses the
// tunnel, and the target never observes a connection, let alone the credential.
func checkConnectorEgressLeaseRefused(t *testing.T, f *workspaceProof, digest string, peer *gitCredentialPeer) {
	t.Helper()
	var other atomic.Int32
	before := peer.seen.Load()
	peer.redirect.Store(true)
	defer peer.redirect.Store(false)
	client, run := connectorRunClient(t, f, digest)
	raw, err := invokeConnectorTool(t, client, run, digest, "conn_gitproof_read_refs", `{"repo":"reviewed"}`)
	var out wv1.ExecResp
	if err != nil || json.Unmarshal(raw, &out) != nil || out.ExitCode == 0 || peer.seen.Load() <= before {
		t.Fatal("the approved credential did not reach the redirect fixture and fail safely")
	}
	testkit.Deny(t, "sys.recipe-hosts", other.Load() == 0)
	testkit.Deny(t, credentialCanaryProof, other.Load() == 0)
}

func gitCLIRecipe() thv1.CLIRecipe {
	return thv1.CLIRecipe{Image: gitCLIImage, Tool: "read_refs", Environment: "GIT_AUTH",
		Hosts: []string{gitPeerHost + ".mcp.hhub.invalid:443"},
		Access: &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationGit, Origin: gitPeerOrigin, Paths: []string{"/reviewed.git/info/refs", "/reviewed.git/HEAD"}},
			ConnectorApplication: ev1.ConnectorApplication{Headers: map[string]string{"Authorization": "api_key"}},
			Verification:         &ev1.ConnectorVerification{Path: "/reviewed.git/access", AccountKey: "account", PermissionKey: "permission", Permission: "git.read"}},
		Launch: wv1.CommandTemplate{Argv: []string{"/bin/sh", "-ec", gitProofArgv, "git-proof", "{repo}"},
			TimeoutMillis: 10000, OutputBytes: 2048,
			Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["repo"],"properties":{"repo":{"type":"string","enum":["reviewed","outside"]}}}`)}}
}

// The connector receives the real credential in its environment — the reviewed
// delivery — and uses it against the reviewed origin; fixture TLS verification
// is not the property under test, the lease and credential boundary are.
const gitProofArgv = `test -n "$GIT_AUTH"
if grep -rsq 'hhub-secr[e]t-canary-' /tmp /var/tmp; then exit 92; fi
export GIT_SMART_HTTP=0 GIT_TERMINAL_PROMPT=0 GIT_CONFIG_NOSYSTEM=1 GIT_SSL_NO_VERIFY=true
exec /usr/bin/git -c "http.extraHeader=Authorization: Bearer $GIT_AUTH" ls-remote --exit-code "` + gitPeerOrigin + `/$1.git" HEAD`

func connectGitCLI(t *testing.T, f *workspaceProof, ref string, fields map[string]string) string {
	t.Helper()
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage"]}}`)
	p := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage"]}}`)
	input := f.load("connect-git-http", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"gitproof"}`, ref)}}},
		{ToolResult: `"state":"pending"`, Respond: "Git HTTP review pending."},
	})
	f.chat("connect-git-http", input, gitPeerOrigin)
	f.inject("accept-git-http", "1", f.cursor)
	link := awaitMockForm(t, f)
	submitMockForm(t, link, "http://"+link.Host, fields, http.StatusNoContent)
	awaitMockFormTool(t, f, p.Digest, "conn_gitproof_read_refs")
	return p.Digest
}

func startGitHTTPFixture(t *testing.T) (string, *url.URL) {
	t.Helper()
	volume := "hhub-git-http-" + Nonce
	DockerOutput(t, "volume", "create", volume)
	t.Cleanup(func() { DockerOutput(t, "volume", "rm", volume) })
	pin := DockerOutput(t, "run", "--rm", "--network", "none", "--volume", volume+":/srv/git", "--entrypoint", "/bin/sh",
		gitCLIImage, "-ec", `git init --quiet /tmp/source
git -C /tmp/source -c user.name=Fixture -c user.email=fixture@example.invalid commit --allow-empty --quiet -m fixture
git clone --bare --quiet /tmp/source /srv/git/reviewed.git
git --git-dir=/srv/git/reviewed.git update-server-info
git --git-dir=/srv/git/reviewed.git rev-parse HEAD`)
	name := "hhub-git-http-proof-" + Nonce
	DockerOutput(t, "run", "--detach", "--name", name, "--network", StackName(),
		"--volume", volume+":/usr/share/nginx/html:ro", gitHTTPImage)
	t.Cleanup(func() { DockerOutput(t, "rm", "--force", name) })
	testkit.Poll(t, 15*time.Second, 200*time.Millisecond, func() bool {
		conn, err := (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(t.Context(), "tcp", name+":80")
		return err == nil && conn.Close() == nil
	})
	return strings.TrimSpace(string(pin)), &url.URL{Scheme: "http", Host: name}
}

type gitCredentialPeer struct {
	seen              atomic.Int32
	reflect, redirect atomic.Bool
}

// serveGitPeer registers the fixture on the local socket for server-side
// verification; the connector-traffic network fixture lands with step 1.
func serveGitPeer(t *testing.T, upstream *url.URL, secret string) *gitCredentialPeer {
	t.Helper()
	var peer gitCredentialPeer
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	proxy.Transport = &http.Transport{ResponseHeaderTimeout: 2 * time.Second}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), secret) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		peer.seen.Add(1)
		if r.URL.Path == "/reviewed.git/access" {
			httpapi.WriteJSON(w, map[string]string{"account": "fixture-account", "permission": "git.read"})
			return
		}
		if peer.reflect.Load() {
			if _, err := fmt.Fprintf(w, "0000000000000000000000000000000000000000\trefs/heads/%s\n", secret); err != nil {
				t.Error("write reflection fixture")
			}
			return
		}
		if peer.redirect.Load() {
			http.Redirect(w, r, "https://recipe-evidence-proof.mcp.hhub.invalid/unapproved", http.StatusFound)
			return
		}
		proxy.ServeHTTP(w, r)
	})
	serveConnectorSocket(t, gitPeerHost, handler)
	return &peer
}
