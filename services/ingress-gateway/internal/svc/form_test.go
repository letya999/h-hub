package svc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

func TestTelegramCredentialFormDoesNotReflectSubmission(t *testing.T) {
	t.Parallel()
	const request = "req-connector-test"
	const token = "fixture-repository-credential"
	mux := Mux(nil, "", "")
	page := httptest.NewRecorder()
	mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/connector-form/"+request+"?lang=ru", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `type="password"`) ||
		!strings.Contains(page.Body.String(), `lang="ru"`) || page.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("form lost its input, locale or cache policy")
	}
	r := httptest.NewRequest(http.MethodPost, "/connector-form/"+request, strings.NewReader(`{"InitData":"telegram-fixture","Value":"`+token+`"}`))
	r.SetPathValue("request", request)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	submitForm(w, r, "", func(_ context.Context, received cv1.SubmitConnectorFormReq) error {
		if received.Request != request || received.InitData != "telegram-fixture" || received.Value != token {
			t.Error("forwarded an incorrect form submission")
		}
		return nil
	})
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("submission did not return a body-free acknowledgement")
	}
}

func TestLoopbackTicketRequiresConfiguredBrowserOrigin(t *testing.T) {
	t.Parallel()
	const origin = "http://127.0.0.1:18719"
	for _, site := range []string{origin, "https://other.example", ""} {
		req := httptest.NewRequest(http.MethodPost, origin+"/connector-form/req-connector-test",
			strings.NewReader(`{"BrowserTicket":"fixture","Value":"fixture-repository-credential"}`))
		req.SetPathValue("request", "req-connector-test")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", site)
		res := httptest.NewRecorder()
		submitForm(res, req, origin, func(_ context.Context, received cv1.SubmitConnectorFormReq) error {
			if site != origin || received.BrowserTicket != "fixture" {
				t.Error("forwarded a foreign browser ticket")
			}
			return nil
		})
		if (res.Code == http.StatusNoContent) != (site == origin) {
			t.Errorf("site %q returned %d", site, res.Code)
		}
	}
}

func TestCredentialFormRendersDeclaredFields(t *testing.T) {
	t.Parallel()
	mux := Mux(nil, "", "")
	req := httptest.NewRequest(http.MethodGet, "/connector-form/req-multiple-fields?lang=ru&fields=client_id,key", nil)
	page := httptest.NewRecorder()
	mux.ServeHTTP(page, req)
	html := page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(html, `name="client_id"`) || !strings.Contains(html, `name="key"`) ||
		strings.Contains(html, `name="value"`) {
		t.Fatal("credential form did not display the declared schema")
	}
}
