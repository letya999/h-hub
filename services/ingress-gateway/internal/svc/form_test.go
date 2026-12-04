package svc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

func TestCredentialFormUsesSiteCodeAndServerSchema(t *testing.T) {
	t.Parallel()
	const origin = "https://forms.example"
	mux := Mux(nil, "", origin, nil)
	page := httptest.NewRecorder()
	mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, origin+"/connector-form/req-connector-test?lang=ru&fields=injected", nil))
	html, csp := page.Body.String(), page.Header().Get("Content-Security-Policy")
	if page.Code != http.StatusOK || !strings.Contains(html, `id="pair-code"`) || !strings.Contains(html, `lang="ru"`) ||
		strings.Contains(html, "injected") || strings.Contains(html+csp, "telegram.org") ||
		!strings.Contains(csp, "frame-ancestors 'none'") || page.Header().Get("Cache-Control") != "no-store" ||
		page.Header().Get("Strict-Transport-Security") != "max-age=31536000" {
		t.Fatal("form lost its pairing, origin policy or server-owned schema")
	}
	loopback := httptest.NewRecorder()
	Mux(nil, "", "http://localhost:18719", nil).ServeHTTP(loopback,
		httptest.NewRequest(http.MethodGet, "http://localhost:18719/connector-form/req-connector-test", nil))
	if loopback.Code != http.StatusOK || loopback.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS must apply only to the configured HTTPS form host")
	}
}

func TestFormForwardsOnlyCiphertextAndRequiresSameOrigin(t *testing.T) {
	t.Parallel()
	for _, origin := range []string{"http://localhost:18719", "https://forms.example"} {
		paired := `{"BrowserTicket":"fixture","Ciphertext":"AAEC"}`
		if strings.HasPrefix(origin, "https://") {
			paired = `{"Ciphertext":"AAEC"}`
		}
		for _, tc := range []formSubmissionCase{
			{origin, paired, http.StatusNoContent},
			{origin, `{"BrowserTicket":"fixture","Fields":{"token":"plaintext"}}`, http.StatusBadRequest},
			{origin, `{"Ciphertext":"AAEC"}`, http.StatusForbidden},
			{"https://other.example", `{"BrowserTicket":"fixture","Ciphertext":"AAEC"}`, http.StatusForbidden},
		} {
			checkFormSubmissionCase(t, origin, tc)
		}
	}
}

type formSubmissionCase struct {
	site, body string
	want       int
}

func checkFormSubmissionCase(t *testing.T, origin string, tc formSubmissionCase) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+"/connector-form/req-connector-test?action=submit", strings.NewReader(tc.body))
	r.SetPathValue("request", "req-connector-test")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", tc.site)
	if tc.want == http.StatusNoContent && strings.HasPrefix(origin, "https://") {
		bindTestBrowser(r)
	}
	w := httptest.NewRecorder()
	submitForm(w, r, origin, func(_ context.Context, in cv1.SubmitConnectorFormReq) error {
		if tc.want != http.StatusNoContent || in.Request != r.PathValue("request") || !bytes.Equal(in.Ciphertext, []byte{0, 1, 2}) ||
			in.Loopback != strings.HasPrefix(origin, "http://") {
			t.Error("forwarded unexpected input")
		}
		return nil
	})
	if w.Code != tc.want || w.Body.Len() != 0 {
		t.Errorf("origin %q and site %q returned %d, want %d", origin, tc.site, w.Code, tc.want)
	}
}

func bindTestBrowser(r *http.Request) {
	const session = "synthetic-browser-session-accepted"
	r.AddCookie(&http.Cookie{Name: browserCookieName(r.PathValue("request")), Value: session})
	r.Header.Set("X-HHub-CSRF", formCSRF(r.PathValue("request"), session))
}

func TestCredentialFormRefusesCrossSiteMutationWithValidBrowser(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest(http.MethodPost, "https://forms.example/connector-form/req-connector-test", strings.NewReader(`{"Cancel":true}`))
	r.SetPathValue("request", "req-connector-test")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://untrusted.example")
	bindTestBrowser(r)
	w := httptest.NewRecorder()
	submitForm(w, r, "https://forms.example", func(context.Context, cv1.SubmitConnectorFormReq) error {
		t.Error("cross-site request reached the broker")
		return nil
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-site mutation returned %d", w.Code)
	}
}

func TestCredentialFormRejectsUnlistedPublicAction(t *testing.T) {
	t.Parallel()
	const origin = "https://forms.example"
	r := httptest.NewRequest(http.MethodPost, origin+"/connector-form/req-connector-test?action=model-step", strings.NewReader(`{}`))
	r.SetPathValue("request", "req-connector-test")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	bindTestBrowser(r)
	w := httptest.NewRecorder()
	submitForm(w, r, origin, func(context.Context, cv1.SubmitConnectorFormReq) error {
		t.Error("unknown action reached the broker")
		return nil
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown action returned %d", w.Code)
	}
}

func TestPublicFormSetsCandidateCookieBeforeBrokerReturnsSchema(t *testing.T) {
	t.Parallel()
	const origin = "https://forms.example"
	req := httptest.NewRequest(http.MethodPost, origin+"/connector-form/req-connector-test/view?fields=injected", strings.NewReader(`{}`))
	req.SetPathValue("request", "req-connector-test")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	viewForm(w, req, origin, func(_ context.Context, in cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error) {
		if in.Request != "req-connector-test" || in.BrowserTicket != "" || in.Loopback || !in.BeginBrowser || in.BrowserSession == "" {
			t.Error("broker view did not receive a fresh candidate bound to the request")
		}
		return cv1.ConnectorFormView{PairingCode: "123456", Snapshot: cv1.FormSnapshot{State: "pairing"}}, nil
	})
	var out cv1.ConnectorFormView
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Fields) != 0 || out.PairingCode != "123456" {
		t.Fatal("unconfirmed form did not load the comparison")
	}
	assertFormSessionCookie(t, w)
}

func assertFormSessionCookie(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].SameSite != http.SameSiteStrictMode ||
		!cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("paired browser did not receive a strict secure cookie")
	}
}
