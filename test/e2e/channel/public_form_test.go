//go:build hhube2e

package channel

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

//go:embed public_form_browser.js
var publicFormBrowser string

const publicBrowserImage = "mcr.microsoft.com/playwright:v1.58.2-noble@sha256:6446946a1d9fd62d9ae501312a2d76a43ee688542b21622056a372959b65d63d"
const publicFormProof = "adr.ingress-ownership.paired-form"
const intakeFormProof = "adr.credential-intake.paired-schema"

func TestPublicTelegramFormReachesOnlyTheReviewedOCIPeer(t *testing.T) {
	testkit.Req(t, publicFormProof, intakeFormProof, "adr.oci-credential-egress.token-at-peer")
	stack := startPublicFormStack(t)
	secret := "hhub-secret-canary-" + rand.Text()
	peer := serveGitPeer(t, secret)
	ref := "command:public-form-" + Nonce + "@1"
	draft := gitCLIRecipe(peer.ca)
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &draft}); err != nil {
		t.Fatal(err)
	}
	f := publicFormUser(t, &stack.bot)
	link := telegramFormOffer(t, f, stack, ref)
	stack.submitInBrowser(t, link, map[string]string{"api_key": secret})
	stack.refuseReplay(t, link, secret)
	stack.bot.wait(t, "Connector connected.")
	const tool = "conn_publicform_read_refs"
	input := f.load("public-oci-call", []workspaceStep{
		{Calls: []workspaceCall{{tool, `{"repo":"reviewed"}`}}},
		{ToolResult: gitFixturePin, ToolHistoryLacks: []string{secret}, Respond: "public form worker checked"},
	})
	stack.bot.text(input)
	stack.bot.wait(t, "public form worker checked")
	if peer.seen.Load() < 2 {
		t.Fatal("credential did not reach the peer during verification and the worker call")
	}
	assertPublicFormCanary(t, stack, []string{secret})
}

func publicFormUser(t *testing.T, bot *publicTelegram) *workspaceProof {
	t.Helper()
	owner := "public-form-" + Nonce + "-" + strings.ToLower(rand.Text()[:6])
	space, link := AddUser(t, owner)
	bot.text("/start " + link)
	bot.wait(t, "Account linked")
	f := &workspaceProof{t: t, scope: OwnerSpace{Owner: owner, Space: space}}
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	spec := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"tools":{"connectors":["publicform"]}}`)
	warmConnectorHarness(t, f.scope.Space, spec.Digest)
	return f
}

func telegramFormOffer(t *testing.T, f *workspaceProof, stack *publicFormStack, ref string) string {
	t.Helper()
	input := f.load("pub-form-"+f.scope.Owner, []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"publicform"}`, ref)}}},
		{ToolResult: `"state":"pending"`, Respond: "public form approval pending"},
	})
	stack.bot.text(input)
	stack.bot.approve(t, stack.bot.wait(t, gitPeerOrigin))
	offer := stack.bot.wait(t, "Enter the credentials required by the approved connector.")
	if len(offer.Keys.Rows) != 1 || len(offer.Keys.Rows[0]) != 1 {
		t.Fatal("Telegram credential offer did not contain the form link")
	}
	link := offer.Keys.Rows[0][0].URL
	pin, err := url.Parse(link)
	if err != nil || !strings.HasPrefix(link, stack.origin+"/connector-form/") || pin.Fragment != "" {
		t.Fatal("public URL contained a browser ticket or left the trusted origin")
	}
	return link
}

func (s *publicFormStack) submitInBrowser(t *testing.T, link string, fields map[string]string) {
	t.Helper()
	request, err := json.Marshal(map[string]any{"link": link, "pin": s.pin, "fields": fields})
	if err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), "docker", "run", "--rm", "--pull", "never", "-i", "--network", StackName(),
		"--memory", "512m", "--pids-limit", "128",
		"--entrypoint", "node", publicBrowserImage, "-e", publicFormBrowser)
	run.Stdin = bytes.NewReader(request)
	var stderr bytes.Buffer
	run.Stderr = &stderr
	stdout, err := run.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	code := bufio.NewScanner(stdout)
	if !code.Scan() || len(code.Text()) != 6 {
		if err := run.Wait(); err != nil {
			t.Fatalf("Chromium comparison proof: %v (%s)", err, stderr.String())
		}
		t.Fatal("browser did not show a six-digit comparison")
	}
	proof := s.bot.wait(t, "Confirm only if it shows this code: "+code.Text())
	s.bot.approve(t, proof)
	if err := run.Wait(); err != nil {
		t.Fatalf("Chromium public form proof: %v (%s)", err, stderr.String())
	}
}

func (s *publicFormStack) refuseReplay(t *testing.T, link, secret string) {
	t.Helper()
	var raw []byte
	select {
	case raw = <-s.submissions:
	default:
		t.Fatal("public ingress did not receive a submission from Chromium")
	}
	var wire cv1.SubmitConnectorFormReq
	if err := json.Unmarshal(raw, &wire); err != nil || len(wire.Ciphertext) == 0 {
		t.Fatal("public ingress did not receive a credential envelope")
	}
	assertCanariesAbsent(t, "public ingress HTTP body", raw, []string{secret})
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(s.ca) {
		t.Fatal("test CA is invalid")
	}
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13},
	}}
	wire.Ciphertext = []byte("different credential envelope")
	status := s.replayStatus(t, client, link, wire)
	if status != http.StatusNoContent && status != http.StatusForbidden {
		t.Fatalf("unexpected status for replayed credential submission: %d", status)
	}
	view, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	view.Path += "/view"
	denied := s.replayStatus(t, client, view.String(), cv1.SubmitConnectorFormReq{BrowserTicket: wire.BrowserTicket}) == http.StatusForbidden
	testkit.Deny(t, publicFormProof, denied)
	testkit.Deny(t, intakeFormProof, denied)
}

func (s *publicFormStack) replayStatus(t *testing.T, client *http.Client, target string, wire cv1.SubmitConnectorFormReq) int {
	t.Helper()
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", s.origin)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode
}

func assertPublicFormCanary(t *testing.T, stack *publicFormStack, canaries []string) {
	t.Helper()
	stack.bot.mu.Lock()
	raw, err := json.Marshal(stack.bot.messages)
	stack.bot.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	assertCanariesAbsent(t, "Telegram transcript", raw, canaries)
	assertCanariesAbsent(t, "public channel logs", DockerOutput(t, "logs", stack.channelContainer), canaries)
	assertCanariesAbsent(t, "public ingress logs", DockerOutput(t, "logs", "proof-ingress-"+Nonce), canaries)
	assertServiceCanaries(t, canaries)
}
