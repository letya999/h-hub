//go:build hhube2e

package channel

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestConnectorAccountsSurviveIndependentRevocation(t *testing.T) {
	testkit.Req(t, "adr.connector-credential-accounts.independent-binding")
	const peerName = "mock-form-proof"
	secret := rand.Text()
	serveFormMCP(t, formPeer{name: peerName, header: "Bearer " + secret})
	f := newWorkspaceProof(t, "credential-account-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	p := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	endpoint := "https://" + peerName + ".mcp.hhub.invalid/mcp"
	first := accountFormOffer(t, f, "primary", endpoint)
	submitMockForm(t, first.link, "http://"+first.link.Host, map[string]string{"api_key": secret}, http.StatusNoContent)
	firstTool := first.waitForTool(t, f, p.Digest)
	second := accountFormOffer(t, f, "alternate", endpoint)
	ref := chooseMockAccount(t, second.link)
	bind := cv1.SubmitConnectorFormReq{BrowserTicket: second.link.Fragment, AccountRef: ref}
	res := postMockForm(t, second.link, "http://"+second.link.Host, bind)
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("link existing account returned %d", res.StatusCode)
	}
	secondTool := second.waitForTool(t, f, p.Digest)
	f.script("shared-account", []workspaceCheck{
		{firstTool, "{}", "credential-verified-in-mock"},
		{secondTool, "{}", "credential-verified-in-mock"},
	})
	deleteConnectorAndVerifyZero(t, f, p.Digest, first.target, firstTool)
	restartBrokerForAccounts(t)
	f.script("shared-account-after-restart", []workspaceCheck{{secondTool, "{}", "credential-verified-in-mock"}})
	checkConnectorProjection(t, f, p.Digest, firstTool, false)
}

type accountOffer struct {
	target   string
	link     *url.URL
	reviewed bool
}

func accountFormOffer(t *testing.T, f *workspaceProof, target, endpoint string) accountOffer {
	t.Helper()
	out := accountOffer{target: target}
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(), `SELECT EXISTS(
		SELECT 1 FROM recipe_catalog WHERE registry='remote' AND recipe#>>'{packaging,endpoint}'=$1)`, endpoint).Scan(&out.reviewed); err != nil {
		t.Fatal(err)
	}
	call := workspaceCall{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":%q,"auth":"bearer"}`, endpoint, target)}
	tag := "connect-account-" + target
	input := f.load(tag, []workspaceStep{{Calls: []workspaceCall{call}}, {ToolResult: `"state":"pending"`, Respond: "review pending"}})
	f.inject(tag, input, 0)
	f.wait("Connect " + target + " with an API key?")
	f.inject("approve-account-"+target, "1", f.cursor)
	out.link = awaitMockForm(t, f)
	return out
}

func (o accountOffer) waitForTool(t *testing.T, f *workspaceProof, digest string) string {
	t.Helper()
	tool := "conn_" + o.target + "_verified_value"
	if !o.reviewed {
		f.wait("Expose these tools from " + o.target + "?")
		f.inject("approve-tools-"+o.target, "1", f.cursor)
	}
	awaitMockFormTool(t, f, digest, tool)
	return tool
}

func chooseMockAccount(t *testing.T, link *url.URL) string {
	t.Helper()
	lookup := *link
	lookup.Path += "/accounts"
	origin := "http://" + lookup.Host
	denied := postMockForm(t, &lookup, origin, cv1.SubmitConnectorFormReq{BrowserTicket: "foreign-ticket"})
	denied.Body.Close()
	testkit.Deny(t, "adr.connector-credential-accounts.independent-binding", denied.StatusCode == http.StatusForbidden)
	res := postMockForm(t, &lookup, origin, cv1.SubmitConnectorFormReq{BrowserTicket: link.Fragment})
	defer res.Body.Close()
	var choices cv1.ConnectorFormAccounts
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&choices) != nil || len(choices.Accounts) != 1 {
		t.Fatalf("expected one paired account choice, status %d", res.StatusCode)
	}
	return choices.Accounts[0].Ref
}

func restartBrokerForAccounts(t *testing.T) {
	t.Helper()
	if err := testkit.NewDocker(t).Restart(t.Context(), StackContainer("credential-broker")); err != nil {
		t.Fatal(err)
	}
	testkit.Poll(t, 30*time.Second, 250*time.Millisecond, func() bool {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, BrokerURL+"/healthz", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := (&http.Client{Timeout: time.Second}).Do(req)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == http.StatusOK
	})
}
