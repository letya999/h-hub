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
	mux := Mux(nil, "", origin)
	page := httptest.NewRecorder()
	mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, origin+"/connector-form/req-connector-test?lang=ru&fields=injected", nil))
	html, csp := page.Body.String(), page.Header().Get("Content-Security-Policy")
	if page.Code != http.StatusOK || !strings.Contains(html, `id="pair-code"`) || !strings.Contains(html, `lang="ru"`) ||
		strings.Contains(html, "injected") || strings.Contains(html+csp, "telegram.org") ||
		!strings.Contains(csp, "frame-ancestors 'none'") || page.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("form lost its pairing, origin policy or server-owned schema")
	}
}

func TestFormForwardsOnlyCiphertextAndRequiresSameOrigin(t *testing.T) {
	t.Parallel()
	for _, origin := range []string{"http://localhost:18719", "https://forms.example"} {
		for _, tc := range []struct {
			site, body string
			want       int
		}{
			{origin, `{"BrowserTicket":"fixture","Ciphertext":"AAEC"}`, http.StatusNoContent},
			{origin, `{"BrowserTicket":"fixture","Fields":{"token":"plaintext"}}`, http.StatusBadRequest},
			{origin, `{"Ciphertext":"AAEC"}`, http.StatusForbidden},
			{"https://other.example", `{"BrowserTicket":"fixture","Ciphertext":"AAEC"}`, http.StatusForbidden},
		} {
			r := httptest.NewRequest(http.MethodPost, origin+"/connector-form/req-connector-test", strings.NewReader(tc.body))
			r.SetPathValue("request", "req-connector-test")
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", tc.site)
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
	}
}

func TestPairedFormLoadsSchemaFromBroker(t *testing.T) {
	t.Parallel()
	const origin = "https://forms.example"
	req := httptest.NewRequest(http.MethodPost, origin+"/connector-form/req-connector-test/view?fields=injected", strings.NewReader(`{"BrowserTicket":"fixture"}`))
	req.SetPathValue("request", "req-connector-test")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	viewForm(w, req, origin, func(_ context.Context, in cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error) {
		if in.Request != "req-connector-test" || in.BrowserTicket != "fixture" || in.Loopback {
			t.Error("broker view did not receive the paired request")
		}
		return cv1.ConnectorFormView{FormDefinition: cv1.FormDefinition{Fields: []cv1.FormField{
			{ID: "reviewed", LabelKey: "form.credential.field", Kind: "text", Required: true, Sensitive: true, Max: 2048},
		}}}, nil
	})
	var out cv1.ConnectorFormView
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Fields) != 1 || out.Fields[0].ID != "reviewed" {
		t.Fatal("form did not load the approved schema")
	}
}
