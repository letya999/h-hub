//go:build hhube2e

package channel

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestPublicBrowserDenialReissuesOnlyAfterChatApproval(t *testing.T) {
	testkit.Req(t, publicFormProof, "adr.credential-intake.attempt-revision", credentialCanaryProof)
	s := startPublicFormStack(t)
	ref := "command:public-reissue-" + Nonce + "@1"
	draft := gitCLIRecipe(nil)
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &draft}); err != nil {
		t.Fatal(err)
	}
	link := telegramFormOffer(t, publicFormUser(t, &s.bot), s, ref)
	browser := pairedFormClient(t, s.ca)
	firstView := publicBrowserAction(t, link, "/view")
	current := readPublicBrowser(t, browser, http.MethodPost, firstView, s.origin)
	if current.Snapshot.State != "pairing" || len(current.Fields)+len(current.PublicKey) != 0 || len(current.PairingCode) != 6 {
		t.Fatal("unconfirmed browser received data beyond the comparison")
	}
	challenge := s.bot.wait(t, "Confirm only if it shows this code: "+current.PairingCode)
	replacement := pairedFormClient(t, s.ca)
	testkit.Deny(t, credentialCanaryProof, s.replayStatus(t, replacement, firstView, cv1.SubmitConnectorFormReq{}) == http.StatusForbidden)
	s.bot.choose(t, challenge, 1)
	review := s.bot.wait(t, "Issue a fresh credential form for publicform?")
	status := s.replayStatus(t, browser, firstView, cv1.SubmitConnectorFormReq{})
	testkit.Deny(t, publicFormProof, status == http.StatusForbidden)
	s.bot.approve(t, review)
	newLink := replacementBrowserLink(t, &s.bot, link)
	confirmPublicBrowser(t, s, replacement, newLink)
	status = s.replayStatus(t, browser, firstView, cv1.SubmitConnectorFormReq{})
	testkit.Deny(t, "adr.credential-intake.attempt-revision", status == http.StatusForbidden)
	testkit.Deny(t, credentialCanaryProof, status == http.StatusForbidden)
}

func TestCredentialCanaryBlocksPairingAttemptLimit(t *testing.T) {
	testkit.Req(t, credentialCanaryProof)
	s := startPublicFormStack(t)
	ref, draft := "command:public-pairing-limit-"+Nonce+"@1", gitCLIRecipe(nil)
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, CLI: &draft}); err != nil {
		t.Fatal(err)
	}
	link := telegramFormOffer(t, publicFormUser(t, &s.bot), s, ref)
	first, foreign := pairedFormClient(t, s.ca), pairedFormClient(t, s.ca)
	view := publicBrowserAction(t, link, "/view")
	pending := readPublicBrowser(t, first, http.MethodPost, view, s.origin)
	challenge := s.bot.wait(t, "Confirm only if it shows this code: "+pending.PairingCode)
	for range 11 {
		testkit.Deny(t, credentialCanaryProof, s.replayStatus(t, foreign, view, cv1.SubmitConnectorFormReq{}) == http.StatusForbidden)
	}
	if afterEleven := readPublicBrowser(t, first, http.MethodPost, view, s.origin); afterEleven.PairingCode != pending.PairingCode {
		t.Fatal("eleven denied attempts changed the legitimate comparison")
	}
	for range 2 {
		testkit.Deny(t, credentialCanaryProof, s.replayStatus(t, foreign, view, cv1.SubmitConnectorFormReq{}) == http.StatusForbidden)
	}
	s.bot.approve(t, challenge)
	testkit.Deny(t, credentialCanaryProof, s.replayStatus(t, first, view, cv1.SubmitConnectorFormReq{}) == http.StatusForbidden)
	s.bot.approve(t, s.bot.wait(t, "Issue a fresh credential form for publicform?"))
	confirmPublicBrowser(t, s, foreign, replacementBrowserLink(t, &s.bot, link))
	testkit.Deny(t, credentialCanaryProof, s.replayStatus(t, first, view, cv1.SubmitConnectorFormReq{}) == http.StatusForbidden)
}

func confirmPublicBrowser(t *testing.T, s *publicFormStack, browser *http.Client, link string) publicBrowserSnapshot {
	t.Helper()
	approved := readPublicBrowser(t, browser, http.MethodPost, publicBrowserAction(t, link, "/view"), s.origin)
	if approved.PairingCode == "" || approved.Snapshot.State != "pairing" {
		t.Fatal("the form did not require chat confirmation")
	}
	s.bot.approve(t, s.bot.wait(t, "Confirm only if it shows this code: "+approved.PairingCode))
	var updated publicBrowserSnapshot
	t.Cleanup(func() {
		if updated.Snapshot.State != "open" || len(updated.PublicKey) == 0 || len(updated.Fields) != 2 {
			t.Logf("replacement form state=%q key=%t fields=%d", updated.Snapshot.State, len(updated.PublicKey) > 0, len(updated.Fields))
		}
	})
	status := publicBrowserAction(t, link, "/status")
	testkit.Poll(t, 15*time.Second, 200*time.Millisecond, func() bool {
		updated = readPublicBrowser(t, browser, http.MethodGet, status, s.origin)
		return updated.Snapshot.State == "open" && len(updated.PublicKey) > 0 && len(updated.Fields) == 2
	})
	return updated
}

func publicBrowserAction(t *testing.T, link, action string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path += action
	return parsed.String()
}

func replacementBrowserLink(t *testing.T, bot *publicTelegram, old string) string {
	t.Helper()
	var link string
	testkit.Poll(t, 30*time.Second, 200*time.Millisecond, func() bool {
		bot.mu.Lock()
		defer bot.mu.Unlock()
		for _, message := range bot.messages {
			if message.Chat != bot.chat || len(message.Keys.Rows) != 1 || len(message.Keys.Rows[0]) != 1 {
				continue
			}
			link = message.Keys.Rows[0][0].URL
			if strings.Contains(link, "/connector-form/") && link != old {
				return true
			}
		}
		return false
	})
	return link
}

type publicBrowserSnapshot struct {
	cv1.ConnectorFormView
	CSRF string
}

func readPublicBrowser(t *testing.T, client *http.Client, method, target, origin string) publicBrowserSnapshot {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, target, strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", origin)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var out publicBrowserSnapshot
	if err := json.NewDecoder(response.Body).Decode(&out); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("read public browser %s: status %d, %v", method, response.StatusCode, err)
	}
	return out
}

func pairedFormClient(t *testing.T, ca []byte) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("test CA is invalid")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Timeout: 4 * time.Second, Jar: jar, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13},
	}}
}
