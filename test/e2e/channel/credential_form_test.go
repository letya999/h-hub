//go:build hhube2e

package channel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMockFormApprovalToCredentialedCall(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.verified-secret-form.single-use-binding", credentialCanaryProof)
	secret := rand.Text()
	checkMockFormConnector(t, formPeer{"mock-form-proof", "bearer", "with an API key?", "Bearer " + secret, map[string]string{"api_key": secret}})
}

func TestMockFormBasicAuthCredentialedCall(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-intake.paired-schema")
	testkit.Req(t, "adr.connector-recipient-approval.exact-address")
	testkit.Req(t, "adr.credential-form-text.reviewed-presentation")
	testkit.Req(t, credentialCanaryProof)
	username, password := "fixture-user", rand.Text()
	header := "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+password))
	checkMockFormConnector(t, formPeer{"mock-form-basic", "basic", "with a username and password?", header,
		map[string]string{"username": username, "password": password}})
}

type formPeer struct {
	name, auth, prompt, header string
	fields                     map[string]string
}

func checkMockFormConnector(t *testing.T, peer formPeer) {
	t.Helper()
	mcp := serveFormMCP(t, peer)
	f := newWorkspaceProof(t, peer.name+"-e2e-"+Nonce)
	canaries := formCanaryValues(peer.fields)
	canaries = append(canaries, strings.TrimPrefix(strings.TrimPrefix(peer.header, "Basic "), "Bearer "))
	finish := watchCredentialCanary(f, canaries)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors","files"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review","workspace.read"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review","workspace.read"]},"config":{"approvals":{"mode":"ask"}}}`)
	target := "proofbridge-" + peer.auth
	tool := "conn_" + target + "_verified_value"
	checkReferenceHermesTools(t, f, "before-form", tool, false)
	runtime := f.container()
	// The provider identity, verification probe and reviewed field text used
	// to come from an operator declaration; they now travel inside the recipe.
	source := importReferenceRecipe(t, "mock-form-"+peer.auth).Ref()
	reviewed := publishedRecipeRef(t, source)
	// A recipe reference carries its credential plan inside, so the call
	// must not repeat the mode; a direct endpoint still takes the hint.
	args := `{"recipe":"` + source + `","target":"` + target + `"`
	if strings.HasPrefix(source, "https://") {
		args += `,"auth":"` + peer.auth + `"`
	}
	call := workspaceCall{"connectors_begin", args + `}`}
	input := f.load("form-start-"+peer.auth, []workspaceStep{{Calls: []workspaceCall{call}}, {ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject("form-start", input, 0)
	// A published recipe is approved as a reviewed one; only a first review
	// names the credential the peer will ask for.
	begin := "Connect " + target + " " + peer.prompt
	if reviewed {
		begin = "Connect local target " + target + " with reviewed recipe"
	}
	f.wait(begin)
	checkConnectorProjection(t, f, active.Digest, tool, false)
	f.inject("form-approve", "1", f.cursor)
	link := awaitMockForm(t, f)
	submitMockForm(t, link, "http://127.0.0.1:1", peer.fields, http.StatusForbidden)
	if peer.auth == "basic" {
		approveExternalProvider(t, link, peer.fields)
	} else {
		checkMockFormReplay(t, f, target, link, peer.fields)
	}
	awaitMockFormTool(t, f, active.Digest, tool)
	checkReferenceHermesTools(t, f, "form-visible", tool, true)
	if got := f.container(); got != runtime {
		t.Fatalf("adding a connector replaced Hermes: %s -> %s", runtime, got)
	}
	f.script("form-verified-call-"+peer.auth, []workspaceCheck{{tool, "{}", "credential-verified-in-mock"}})
	checkCredentialedCallBoundary(t, f, active.Digest, tool, mcp)
	assertStatusCards(t, f, target)
	finish()
	assertFormCanary(t, f, peer.fields)
	deleteConnectorAndVerifyZero(t, f, active.Digest, target, tool)
	checkReferenceHermesTools(t, f, "after-form-delete", tool, false)
	if got := f.container(); got != runtime {
		t.Fatalf("removing a connector replaced Hermes: %s -> %s", runtime, got)
	}
}

func checkCredentialedCallBoundary(t *testing.T, f *workspaceProof, digest, tool string, peer *mockFormMCP) {
	t.Helper()
	if peer.verified.Load() != 1 || peer.calls.Load() == 0 {
		t.Fatal("expected one protected credential verification and a credentialed tool call")
	}
	f.script("denied-model-secret-tool-"+f.scope.Owner, []workspaceCheck{{"files_read", `{"path":"/run/hhub-secrets/credential-broker/db-key"}`,
		locale.T(locale.EN, "err.workspace-absolute")}})
	peer.reflect.Store(true)
	client, run := connectorRunClient(t, f, digest)
	_, err := invokeConnectorTool(t, client, run, digest, tool, "{}")
	testkit.Deny(t, credentialCanaryProof, err != nil && peer.reflected.Load() == 1)
	assertCanariesAbsent(t, "reflected MCP error", []byte(fmt.Sprint(err)), []string{peer.header, strings.TrimPrefix(peer.header, "Bearer ")})
}

func checkMockFormReplay(t *testing.T, f *workspaceProof, target string, first *url.URL, fields map[string]string) {
	t.Helper()
	old := sealMockForm(t, first, fields)
	next := reissueOnboardingForm(t, f, target, first)
	origin := "http://" + next.Host
	old.BrowserTicket = next.Fragment
	testkit.Deny(t, credentialCanaryProof, mockSubmissionStatus(t, next, origin, old) == http.StatusForbidden)
	current := sealMockForm(t, next, fields)
	testkit.Deny(t, credentialCanaryProof, mockSubmissionStatus(t, next, "https://foreign.invalid", current) == http.StatusForbidden)
	checkFormStatus(t, postMockForm(t, next, origin, current), http.StatusNoContent)
	status := mockSubmissionStatus(t, next, origin, current)
	if status != http.StatusNoContent && status != http.StatusForbidden {
		t.Fatalf("repeated credential ciphertext returned %d", status)
	}
}

func mockSubmissionStatus(t *testing.T, link *url.URL, origin string, proof credv1.SubmitConnectorFormReq) int {
	t.Helper()
	resp := postMockForm(t, link, origin, proof)
	checkFormStatus(t, resp, resp.StatusCode)
	return resp.StatusCode
}

func reviewedFormRecipe(t *testing.T, endpoint string, branded bool) bool {
	t.Helper()
	var reviewed bool
	// A draft is not a review: only a published revision spares the caller
	// the tool-exposure approval.
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT EXISTS (
		SELECT 1 FROM recipe_catalog r JOIN fsm.machines m
		ON m.kind='connector-recipe' AND m.id=r.recipe_ref AND m.state='published'
		WHERE r.registry='remote'
		AND COALESCE(r.recipe#>>'{packaging,endpoint}', r.recipe->>'remote_url')=$1
		AND r.recipe#>'{requirements,0,auth,0,http,destination}' IS NOT NULL
		AND (NOT $2 OR r.recipe#>>'{requirements,0,auth,0,http,provider,name}'='GitHub'))`, endpoint, branded).Scan(&reviewed); err != nil {
		t.Fatal(err)
	}
	return reviewed
}

func publishedRecipeRef(t *testing.T, ref string) bool {
	t.Helper()
	var published bool
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT EXISTS (
		SELECT 1 FROM recipe_catalog r JOIN fsm.machines m
		ON m.kind='connector-recipe' AND m.id=r.recipe_ref AND m.state='published'
		WHERE r.recipe_ref=$1)`, ref).Scan(&published); err != nil {
		t.Fatal(err)
	}
	return published
}

func approveExternalProvider(t *testing.T, link *url.URL, fields map[string]string) {
	t.Helper()
	const invariant = "adr.connector-recipient-approval.exact-address"
	proof := credv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment}
	viewURL := *link
	viewURL.Path += "/view"
	origin := "http://" + link.Host
	response := postMockForm(t, &viewURL, origin, proof)
	defer response.Body.Close() //nolint:errcheck // this fixture reads the response before returning
	var form credv1.ConnectorFormView
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&form) != nil {
		t.Fatalf("recipient review was unavailable: status %d", response.StatusCode)
	}
	if !form.Recipient.Confirm || form.Recipient.Provider != "GitHub" || form.Recipient.Authority != "https://mock-form-basic.mcp.hhub.invalid" {
		t.Fatal("a branded recipe did not require confirmation for its external recipient")
	}
	if !slices.ContainsFunc(form.Fields, func(field credv1.FormField) bool {
		return field.ID == "username" && field.Label.EN == "Marketplace login" && field.Label.RU == "Логин маркетплейса" && field.Help.EN != ""
	}) {
		t.Fatal("the form lost the reviewed field text")
	}
	proof.Ciphertext = testkit.SealForm(t, form.PublicKey, form.Context, credv1.FormKeyContext,
		map[string]any{"Values": fields, "ConfirmRecipient": true})
	assertTamperedRecipientRefused(t, link, form, fields)
	unconfirmed := postMockForm(t, link, origin, proof)
	testkit.Deny(t, invariant, unconfirmed.StatusCode == http.StatusForbidden)
	checkFormStatus(t, unconfirmed, http.StatusForbidden)
	proof.ConfirmRecipient = true
	missingConsent := proof
	missingConsent.Ciphertext = testkit.SealForm(t, form.PublicKey, form.Context, credv1.FormKeyContext, map[string]any{"Values": fields})
	refused := postMockForm(t, link, origin, missingConsent)
	testkit.Deny(t, invariant, refused.StatusCode == http.StatusForbidden)
	checkFormStatus(t, refused, http.StatusForbidden)
	checkFormStatus(t, postMockForm(t, link, origin, proof), http.StatusNoContent)
}

func assertTamperedRecipientRefused(t *testing.T, link *url.URL, form credv1.ConnectorFormView, fields map[string]string) {
	t.Helper()
	changed := sha256.Sum256(append(bytes.Clone(form.Context), "https://unapproved.invalid"...))
	proof := credv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment, ConfirmRecipient: true,
		Ciphertext: testkit.SealForm(t, form.PublicKey, changed[:], credv1.FormKeyContext,
			map[string]any{"Values": fields, "ConfirmRecipient": true})}
	testkit.Deny(t, credentialCanaryProof, mockSubmissionStatus(t, link, "http://"+link.Host, proof) == http.StatusForbidden)
}

func assertFormCanary(t *testing.T, f *workspaceProof, fields map[string]string) {
	t.Helper()
	canaries := formCanaryValues(fields)
	input := f.load("check-form-model-"+f.scope.Owner, []workspaceStep{{ToolHistoryLacks: canaries, Respond: "credential history checked"}})
	f.chat("check-form-model", input, "credential history checked")
	out, err := MockClient(t, f.scope.Owner, "ReadOutbox").ReadOutbox(t.Context(), cv1.ReadOutboxReq{External: f.scope.Owner})
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range out.Messages {
		assertCanariesAbsent(t, "chat history", []byte(message.Body), canaries)
	}
	assertServiceCanaries(t, canaries)
	assertCanariesAbsent(t, "runtime environment", DockerOutput(t, "inspect", f.container()), canaries)
}


// assertStatusCards proves the operation projection reached the owner as
// living cards: the final card is terminal, carries the elapsed total and
// keeps every step visible. A failure prints the outbox so the real
// rendering is visible in the test output.
func assertStatusCards(t *testing.T, f *workspaceProof, target string) {
	t.Helper()
	out, err := MockClient(t, f.scope.Owner, "ReadOutbox").ReadOutbox(t.Context(), cv1.ReadOutboxReq{External: f.scope.Owner})
	if err != nil {
		t.Fatal(err)
	}
	var cards, bodies []string
	for _, m := range out.Messages {
		line := m.Body
		if len(line) > 200 {
			line = line[:200]
		}
		bodies = append(bodies, line)
		if strings.Contains(m.Body, "Installing "+target) {
			cards = append(cards, m.Body)
		}
	}
	if len(cards) == 0 {
		t.Fatalf("no status card for %s; outbox:\n%s", target, strings.Join(bodies, "\n---\n"))
	}
	final := cards[len(cards)-1]
	if !strings.Contains(final, "connected in") || !strings.Contains(final, "✓ Prepare") {
		t.Fatalf("final card not terminal or misses steps:\n%s\nall cards:\n%s", final, strings.Join(cards, "\n---\n"))
	}
	testkit.Req(t, "adr.operation-status.projection")
}

func formCanaryValues(fields map[string]string) []string {
	var canaries []string
	for _, value := range fields {
		if value != "fixture-user" {
			canaries = append(canaries, value)
		}
	}
	return canaries
}

func assertServiceCanaries(t *testing.T, canaries []string) {
	t.Helper()
	for _, service := range []string{"channel-hub", "ingress-gateway", "credential-broker", "tool-hub", "egress-gateway",
		"model-gateway", "task-engine", "spawn-controller", "identity-hub", "memory-hub"} {
		assertCanariesAbsent(t, service+" logs", DockerOutput(t, "logs", StackContainer(service)), canaries)
	}
	assertCanariesAbsent(t, "scripted model logs", DockerOutput(t, "logs", StackName()+"-scripted-model-1"), canaries)
}

func assertCanariesAbsent(t *testing.T, surface string, data []byte, canaries []string) {
	t.Helper()
	for _, value := range canaries {
		if bytes.Contains(data, []byte(value)) {
			t.Fatalf("synthetic credential appeared in %s", surface)
		}
	}
}

func awaitMockForm(t *testing.T, f *workspaceProof) *url.URL {
	t.Helper()
	after := f.cursor
	f.wait("/connector-form/")
	out, err := MockClient(t, f.scope.Owner, "ReadOutbox").ReadOutbox(t.Context(), cv1.ReadOutboxReq{External: f.scope.Owner, After: after})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range out.Messages {
		if m.Seq != f.cursor || m.Kind != "request" {
			continue
		}
		_, link, _ := strings.Cut(m.Body, "\n\n")
		u, err := url.Parse(strings.TrimSpace(link))
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Fragment == "" {
			t.Fatal("mock credential form must carry a loopback URL with a browser ticket")
		}
		return u
	}
	t.Fatal("mock outbox did not deliver a credential form request")
	return nil
}

func submitMockForm(t *testing.T, link *url.URL, origin string, fields map[string]string, want int) {
	t.Helper()
	if want != http.StatusForbidden {
		checkFormStatus(t, postMockForm(t, link, origin, sealMockForm(t, link, fields)), want)
		return
	}
	view := *link
	view.Path += "/view"
	checkFormStatus(t, postMockForm(t, &view, origin, credv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment}), want)
}

func sealMockForm(t *testing.T, link *url.URL, fields map[string]string) credv1.SubmitConnectorFormReq {
	t.Helper()
	proof := credv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment}
	viewURL := *link
	viewURL.Path += "/view"
	view := postMockForm(t, &viewURL, "http://"+link.Host, proof)
	defer view.Body.Close()
	var shape credv1.ConnectorFormView
	if view.StatusCode != http.StatusOK || json.NewDecoder(view.Body).Decode(&shape) != nil {
		t.Fatalf("paired form schema was unavailable, status %d", view.StatusCode)
	}
	values := any(fields)
	if shape.Recipient.Confirm {
		values = map[string]any{"Values": fields, "ConfirmRecipient": true}
		proof.ConfirmRecipient = true
	}
	proof.Ciphertext = testkit.SealForm(t, shape.PublicKey, shape.Context, credv1.FormKeyContext, values)
	return proof
}

func checkFormStatus(t *testing.T, res *http.Response, want int) {
	t.Helper()
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("form submission returned %d, want %d", res.StatusCode, want)
	}
	if _, err := io.Copy(io.Discard, res.Body); err != nil {
		t.Fatal(err)
	}
}

func postMockForm(t *testing.T, link *url.URL, origin string, payload credv1.SubmitConnectorFormReq) *http.Response {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://ingress-gateway:9000"+link.RequestURI(), bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = link.Host
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func awaitMockFormTool(t *testing.T, f *workspaceProof, digest, tool string) {
	t.Helper()
	c, token := connectorRunClient(t, f, digest)
	testkit.Poll(t, 45*time.Second, 250*time.Millisecond, func() bool {
		p, err := c.Projection(t.Context(), thv1.ProjectionReq{Run: token, Digest: digest})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(p.Core, func(def thv1.ToolInfo) bool { return def.Name == tool })
	})
}

type mockFormMCP struct {
	header                     string
	accepted                   atomic.Value
	verified, calls, reflected atomic.Int32
	reflect                    atomic.Bool
}

func serveFormMCP(t *testing.T, peer formPeer) *mockFormMCP {
	t.Helper()
	state := &mockFormMCP{header: peer.header}
	state.accepted.Store(peer.header)
	api := mcp.NewServer(&mcp.Implementation{Name: peer.name, Version: "1"}, nil)
	mcp.AddTool(api, &mcp.Tool{Name: "verified_value"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		state.calls.Add(1)
		if state.reflect.Load() {
			state.reflected.Add(1)
			return nil, nil, errors.New(peer.header)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "credential-verified-in-mock"}}}, nil, nil
	})
	mcpHTTP := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return api }, &mcp.StreamableHTTPOptions{Stateless: true})
	serveConnectorSocket(t, peer.name, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != state.accepted.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/permission" {
			state.verified.Add(1)
			httpapi.WriteJSON(w, map[string]string{"account": peer.name, "permission": "fixture.read"})
			return
		}
		mcpHTTP.ServeHTTP(w, r)
	}))
	return state
}

func serveConnectorSocket(t *testing.T, name string, handler http.Handler) {
	t.Helper()
	dir := "/run/hhub-local-mcp/" + name
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The shared socket volume survives killed runs; a stale socket file
	// must not fail a fresh bind while a live listener would still hold it.
	_ = os.Remove(dir + "/mcp.sock")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", dir+"/mcp.sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	if err := os.Chmod(dir+"/mcp.sock", 0o666); err != nil {
		t.Fatal(err)
	}
	server := &http.Server{ReadHeaderTimeout: time.Second, Handler: handler}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
}
