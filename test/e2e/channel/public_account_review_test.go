//go:build hhube2e

package channel

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestPrivateChatCanRejectVerifiedFirstAccount(t *testing.T) {
	const invariant = "adr.credential-intake.first-account-rollback"
	testkit.Req(t, invariant)
	s := startPublicFormStack(t)
	_, upstream := startGitHTTPFixture(t)
	user, secret := "first-account-"+rand.Text(), "hhub-account-check-"+rand.Text()
	peer := serveGitPeer(t, upstream, user, secret)
	ref := "command:public-account-" + Nonce + "@1"
	draft := gitCLIRecipe()
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &draft}); err != nil {
		t.Fatal(err)
	}
	link := telegramFormOffer(t, publicFormUser(t, &s.bot), s, ref)
	browser := pairedFormClient(t, s.ca)
	view := confirmPublicBrowser(t, s, browser, link)
	fields := map[string]string{"username": user, "password": secret}
	submitPublicCredential(t, browser, link, view, fields)
	notice := s.bot.wait(t, "Access verified for account #"+cv1.ProviderAccount(user)[:12]+".")
	if peer.seen.Load() == 0 || len(notice.Keys.Rows) != 1 || len(notice.Keys.Rows[0]) != 1 || notice.Keys.Rows[0][0].Text != "Not my account" {
		t.Fatal("the verified account and its rejection action did not reach the linked chat")
	}
	s.bot.approve(t, notice)
	s.bot.wait(t, "Access for this connection was removed.")
	status := s.replayStatus(t, browser, publicBrowserAction(t, link, "/view"), cv1.SubmitConnectorFormReq{})
	testkit.Deny(t, invariant, status == http.StatusForbidden)
	assertPublicFormCanary(t, s, []string{user, secret})
}

func submitPublicCredential(t *testing.T, browser *http.Client, link string, view publicBrowserSnapshot, fields map[string]string) {
	t.Helper()
	ciphertext := testkit.SealForm(t, view.PublicKey, view.Context, cv1.FormKeyContext, fields)
	input, err := json.Marshal(cv1.SubmitConnectorFormReq{Ciphertext: ciphertext, Revision: view.Snapshot.Revision})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, link, bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	query := request.URL.Query()
	query.Set("action", "submit")
	request.URL.RawQuery = query.Encode()
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", request.URL.Scheme+"://"+request.URL.Host)
	request.Header.Set("X-HHub-CSRF", view.CSRF)
	response, err := browser.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("public credential submission returned %d", response.StatusCode)
	}
}
