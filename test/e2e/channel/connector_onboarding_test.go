//go:build hhube2e

package channel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestUnknownGitLinkBuildsAfterReview(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-source-discovery.first-link")
	canary := "hhub-canary-" + rand.Text()
	var reads atomic.Int32
	serveConnectorSocket(t, "git-onboarding", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+canary {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reads.Add(1)
		httpapi.WriteJSON(w, map[string]string{"account": "git-fixture", "permission": "source.read", "value": "credential-verified"})
	}))
	f, digest := onboardingOwner(t, "new-git-"+Nonce, `["newgit"]`)
	const link = "https://github.com/octocat/Hello-World/tree/7fd1a60b01f91b314f59955a4e4d4e80d8edf11d"
	startOnboarding(f, link, "newgit", false)
	checkConnectorProjection(t, f, digest, "conn_newgit_source", false)
	testkit.Deny(t, "adr.connector-source-discovery.first-link", reads.Load() == 0)
	f.inject("approve-git-onboarding", "1", f.cursor)
	form := reissueOnboardingForm(t, f, "newgit", awaitMockForm(t, f))
	submitMockForm(t, form, "http://"+form.Host, map[string]string{"api_key": canary}, http.StatusNoContent)
	awaitMockFormTool(t, f, digest, "conn_newgit_source")
	result := callBuiltGitConnector(t, f, digest)
	if reads.Load() < 2 {
		t.Fatal("credential did not reach the peer during verification and the worker call")
	}
	assertCanariesAbsent(t, "Git connector result", result, []string{canary})
	assertFormCanary(t, f, map[string]string{"api_key": canary})
}

func reissueOnboardingForm(t *testing.T, f *workspaceProof, target string, old *url.URL) *url.URL {
	t.Helper()
	input := f.load("replace-git-form", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_edit", fmt.Sprintf(`{"target":%q,"action":"resend"}`, target)}}},
		{ToolResult: `"state":"pending"`, Respond: "Form replacement pending."},
	})
	f.chat("replace-git-form", input, "Issue a fresh credential form for "+target+"?")
	f.inject("approve-form-replacement", "1", f.cursor)
	next := awaitMockForm(t, f)
	if next.Path == old.Path {
		t.Fatal("replacement reused the old credential form")
	}
	status := *old
	status.Path += "/status"
	resp := postMockForm(t, &status, "http://"+old.Host, cv1.SubmitConnectorFormReq{BrowserTicket: old.Fragment})
	defer resp.Body.Close()
	testkit.Deny(t, "adr.credential-intake.attempt-revision", resp.StatusCode == http.StatusForbidden)
	return next
}

func callBuiltGitConnector(t *testing.T, f *workspaceProof, digest string) []byte {
	t.Helper()
	result := approveTestConnectorWrite(t, f, digest, "source",
		workspaceCheck{"conn_newgit_source", "{}", "Hello World! credential-verified"})
	if !bytes.Contains(result, []byte("Hello World! credential-verified")) {
		t.Fatal("the built connector did not return the pinned source and the authenticated peer result")
	}
	return result
}

const fixtureIssuer = "https://oauth-proof.mcp.hhub.invalid"
const fixtureCodeIssuer = "https://oauth-code-proof.mcp.hhub.invalid"

func TestRegisteredProviderOnboardingCompletesOAuthAndDevice(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-intake.registered-provider")
	for _, flow := range []string{"authorization-code", "device", "device-code-only"} {
		t.Run(flow, func(t *testing.T) {
			token := rand.Text()
			peer := onboardingProvider{access: token, code: rand.Text(), omitQR: flow == "device-code-only", issuer: fixtureIssuer}
			if flow == "authorization-code" {
				peer.issuer = fixtureCodeIssuer
			}
			peer.start(t)
			f, digest := onboardingOwner(t, "new-oauth-"+flow+"-"+Nonce, `["sign-in"]`)
			var known bool
			if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM recipe_catalog
				WHERE registry='remote' AND recipe#>>'{source,endpoint}'=$1)`, peer.issuer+"/mcp").Scan(&known); err != nil {
				t.Fatal(err)
			}
			startOnboarding(f, peer.issuer+"/mcp", "sign-in", known)
			f.inject("approve-onboarding-"+flow, "1", f.cursor)
			link := awaitMockForm(t, f)
			mode := flow
			if peer.omitQR {
				mode = "device"
			}
			start := beginProviderLogin(t, link, mode, 0)
			if flow == "authorization-code" {
				completeProviderLogin(t, link, start, &peer)
			} else {
				proveDeviceLogin(t, link, start, &peer)
			}
			finishProviderOnboarding(t, f, digest, token, known)
		})
	}
}

func onboardingOwner(t *testing.T, name, targets string) (*workspaceProof, string) {
	t.Helper()
	f := newWorkspaceProof(t, name)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	spec := f.activate("user", fmt.Sprintf(`{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"config":{"approvals":{"mode":"ask"}},"tools":{"connectors":%s}}`, targets))
	warmConnectorHarness(t, f.scope.Space, spec.Digest)
	return f, spec.Digest
}

func warmConnectorHarness(t *testing.T, space, digest string) {
	t.Helper()
	// Measure connector onboarding once this installation has a warm harness.
	spawn := TaskServiceSpawnClient(t, space)
	testkit.Poll(t, 150*time.Second, 500*time.Millisecond, func() bool {
		runtime, err := spawn.EnsureRuntime(t.Context(), sv1.EnsureRuntimeReq{Space: space, Digest: digest})
		return err == nil && runtime.Ready
	})
}

func startOnboarding(f *workspaceProof, link, target string, known bool) {
	input := f.load("onboarding-"+target+"-"+f.scope.Owner, []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":%q}`, link, target)}}},
		{ToolResult: `"state":"pending"`, Respond: "Connector review pending."},
	})
	f.inject("onboarding-"+target, input, 0)
	if known {
		f.wait("Connect local target " + target + " with reviewed recipe")
		return
	}
	if target == "sign-in" {
		f.wait("Inspect the MCP tools at " + link)
		f.inject("approve-inspection-"+f.scope.Owner, "1", f.cursor)
		f.wait("Allow browser sign-in for " + target)
	} else {
		f.wait("Connect " + target)
	}
}

func finishProviderOnboarding(t *testing.T, f *workspaceProof, digest, token string, known bool) {
	t.Helper()
	const tool = "conn_sign-in_verified_value"
	if !known {
		f.wait("Expose these tools from sign-in?")
		f.inject("accept-provider-inventory", "1", f.cursor)
	}
	awaitMockFormTool(t, f, digest, tool)
	f.script("call-authenticated-provider-"+f.scope.Owner, []workspaceCheck{{tool, "{}", "provider-permission-checked"}})
	assertFormCanary(t, f, map[string]string{"value": token})
}

func beginProviderLogin(t *testing.T, link *url.URL, mode string, revision int64) cv1.StartConnectorOAuthResp {
	t.Helper()
	target := *link
	target.RawQuery = "action=" + mode
	response := postMockForm(t, &target, "http://"+link.Host, cv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment, Revision: revision})
	defer response.Body.Close()
	var out cv1.StartConnectorOAuthResp
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&out) != nil {
		t.Fatalf("provider sign-in failed with status %d", response.StatusCode)
	}
	return out
}

func completeProviderLogin(t *testing.T, link *url.URL, started cv1.StartConnectorOAuthResp, peer *onboardingProvider) {
	t.Helper()
	auth, err := url.Parse(started.AuthorizationURL)
	if err != nil || "https://"+auth.Host != peer.issuer || auth.Query().Get("code_challenge_method") != "S256" ||
		auth.Query().Get("response_mode") != "form_post" {
		t.Fatal("no pinned provider URL with PKCE S256")
	}
	peer.challenge.Store(auth.Query().Get("code_challenge"))
	callback := url.Values{"state": {auth.Query().Get("state")}, "code": {peer.code}, "iss": {peer.issuer}}
	foreign := url.Values{"state": callback["state"], "code": callback["code"], "iss": {"https://foreign.example"}}
	got := returnProviderCode(t, link, foreign)
	testkit.Deny(t, "adr.credential-intake.registered-provider", got == "/connector-oauth/finished" && peer.exchanges.Load() == 0)
	for range 2 {
		if got := returnProviderCode(t, link, callback); got != link.Path {
			t.Fatalf("callback did not return to the clean form URL: %q", got)
		}
	}
	if peer.exchanges.Load() != 1 {
		t.Fatal("callback replay exchanged the code more than once")
	}
}

func returnProviderCode(t *testing.T, link *url.URL, query url.Values) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		"http://ingress-gateway:9000"+cv1.ConnectorOAuthCallback, strings.NewReader(query.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = link.Host
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback returned %d", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func proveDeviceLogin(t *testing.T, link *url.URL, started cv1.StartConnectorOAuthResp, peer *onboardingProvider) {
	t.Helper()
	device := started.Device
	if device == nil || device.UserCode != "ONE-TIME" || device.VerificationURI != fixtureIssuer+"/approve" {
		t.Fatal("paired device prompt does not contain the approved address and code")
	}
	checkDeviceRendering(t, link, peer.omitQR)
	if peer.omitQR {
		proveDeviceDecision(t, link, peer)
	}
	testkit.Poll(t, 10*time.Second, 100*time.Millisecond, func() bool { return peer.polls.Load() > 0 })
	peer.complete.Store(true)
}

func proveDeviceDecision(t *testing.T, link *url.URL, peer *onboardingProvider) {
	t.Helper()
	const invariant = "adr.credential-verdict.awaiting-decision"
	testkit.Req(t, invariant)
	peer.unknownPoll.Store(true)
	statusURL := *link
	statusURL.Path += "/status"
	var snapshot cv1.FormSnapshot
	testkit.Poll(t, 15*time.Second, 250*time.Millisecond, func() bool {
		reply := postMockForm(t, &statusURL, "http://"+link.Host, cv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment})
		defer reply.Body.Close()
		var body cv1.ConnectorFormView
		if reply.StatusCode != http.StatusOK || json.NewDecoder(reply.Body).Decode(&body) != nil {
			return false
		}
		snapshot = body.Snapshot
		return snapshot.State == cv1.FormAwaitingDecision
	})
	if snapshot.Device != nil || !slices.Contains(snapshot.Actions, "retry-intake") {
		t.Fatal("unknown polling result left the old grant visible or supplied no decision")
	}
	retryURL := *link
	retryURL.RawQuery = "action=retry-intake"
	reply := postMockForm(t, &retryURL, "http://"+link.Host, cv1.SubmitConnectorFormReq{BrowserTicket: "foreign", Revision: snapshot.Revision})
	testkit.Deny(t, invariant, reply.StatusCode == http.StatusForbidden)
	checkFormStatus(t, reply, http.StatusForbidden)
	proof := cv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment, Revision: snapshot.Revision}
	checkFormStatus(t, postMockForm(t, &retryURL, "http://"+link.Host, proof), http.StatusNoContent)
	checkFormStatus(t, postMockForm(t, &retryURL, "http://"+link.Host, proof), http.StatusForbidden)
	next := beginProviderLogin(t, link, "device", snapshot.Revision+1)
	if next.Device == nil || peer.issued.Load() != 2 {
		t.Fatal("the decision failed to authorize a fresh device grant")
	}
	checkDeviceRendering(t, link, true)
}

func checkDeviceRendering(t *testing.T, link *url.URL, codeOnly bool) {
	t.Helper()
	target := *link
	target.Path += "/status"
	response := postMockForm(t, &target, "http://"+link.Host, cv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment})
	defer response.Body.Close()
	var out struct {
		Snapshot cv1.FormSnapshot
		QR       []byte
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&out) != nil || out.Snapshot.Device == nil {
		t.Fatalf("restore device prompt from the paired page: HTTP %d", response.StatusCode)
	}
	if codeOnly {
		if len(out.QR) != 0 || out.Snapshot.Device.UserCode == "" || out.Snapshot.Device.VerificationURI == "" {
			t.Fatal("device screen lost the verification address or code")
		}
		return
	}
	if _, err := png.Decode(bytes.NewReader(out.QR)); err != nil {
		t.Fatalf("local device QR was not a PNG: %v", err)
	}
}

type onboardingProvider struct {
	access, code             string
	issuer                   string
	challenge                atomic.Value
	exchanges, polls, issued atomic.Int32
	complete, unknownPoll    atomic.Bool
	omitQR                   bool
}

func (p *onboardingProvider) start(t *testing.T) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture-oauth", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "verified_value", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "provider-permission-checked"}}}, nil, nil
	})
	mux := http.NewServeMux()
	stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	mux.Handle("/mcp", p.authorized(stream))
	mux.Handle("/permission", p.authorized(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpapi.WriteJSON(w, map[string]string{"account": "alice-fixture", "permission": "fixture.read"})
	})))
	mux.HandleFunc("POST /device", func(w http.ResponseWriter, _ *http.Request) {
		device := map[string]any{"device_code": fmt.Sprintf("%s-%d", p.code, p.issued.Add(1)), "user_code": "ONE-TIME", "expires_in": 60, "interval": 1,
			"verification_uri": fixtureIssuer + "/approve"}
		if !p.omitQR {
			device["verification_uri_complete"] = fixtureIssuer + "/approve?user_code=ONE-TIME"
		}
		httpapi.WriteJSON(w, device)
	})
	mux.HandleFunc("POST /token", p.token)
	name := strings.TrimSuffix(strings.TrimPrefix(p.issuer, "https://"), ".mcp.hhub.invalid")
	serveConnectorSocket(t, name, mux)
}

func (p *onboardingProvider) authorized(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+p.access {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (p *onboardingProvider) token(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil || r.Form.Get("client_id") != "hhub-fixture" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Form.Get("grant_type") == "authorization_code" {
		hash := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != p.code || p.challenge.Load() != base64.RawURLEncoding.EncodeToString(hash[:]) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p.exchanges.Add(1)
	} else if r.Form.Get("device_code") != fmt.Sprintf("%s-%d", p.code, p.issued.Load()) {
		w.WriteHeader(http.StatusBadRequest)
		return
	} else {
		p.polls.Add(1)
		if p.unknownPoll.Swap(false) {
			w.WriteHeader(http.StatusBadRequest)
			httpapi.WriteJSON(w, map[string]string{"error": "unexpected-provider-result"})
			return
		}
		if !p.complete.Load() {
			w.WriteHeader(http.StatusBadRequest)
			httpapi.WriteJSON(w, map[string]string{"error": "authorization_pending"})
			return
		}
	}
	httpapi.WriteJSON(w, map[string]any{"access_token": p.access, "token_type": "Bearer", "expires_in": 600, "scope": "fixture.read"})
}
