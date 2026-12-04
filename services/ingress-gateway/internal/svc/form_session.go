package svc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

func browserCookieName(request string) string { return "__Host-hhub-form-" + request }

func browserSession(r *http.Request) string {
	cookie, err := r.Cookie(browserCookieName(r.PathValue("request")))
	if err != nil || len(cookie.Value) < 26 || len(cookie.Value) > 64 {
		return ""
	}
	return cookie.Value
}

func setBrowserCookie(w http.ResponseWriter, req cv1.SubmitConnectorFormReq, expires int64) {
	deadline := time.Unix(expires, 0)
	http.SetCookie(w, &http.Cookie{Name: browserCookieName(req.Request), Value: req.BrowserSession,
		Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: deadline})
}

func formCSRF(request, token string) string {
	if token == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("connector form csrf v1\x00"+request+"\x00"+token)))
}

func authorizeFormMutation(r *http.Request, req *cv1.SubmitConnectorFormReq) bool {
	if req.Loopback {
		return req.BrowserTicket != ""
	}
	req.BrowserSession = browserSession(r)
	want := formCSRF(req.Request, req.BrowserSession)
	return req.BrowserTicket == "" && want != "" &&
		subtle.ConstantTimeCompare([]byte(want), []byte(r.Header.Get("X-HHub-CSRF"))) == 1
}

func credentialFormActions(form cv1.ConnectorFormView) []string {
	s := form.Snapshot
	switch s.State {
	case "ready":
		if s.Activation == "launch-failed" {
			return []string{"retry-launch"}
		}
	case cv1.FormAwaitingDecision:
		return []string{"retry-intake", "cancel"}
	case "pending":
		return []string{"cancel"}
	case "open":
		if !form.OAuth {
			return []string{"submit", "cancel"}
		}
		switch s.Reason {
		case "registering", "exchanging", "uncertain", "polling":
			return []string{"cancel"}
		case "device-expired":
			return []string{"device", "cancel"}
		case "waiting":
			if s.Device != nil {
				return []string{"cancel"}
			}
			return []string{"authorization-code", "cancel"}
		}
		if len(form.Methods) == 0 {
			return []string{"authorization-code", "cancel"}
		}
		return append([]string{"cancel"}, form.Methods...)
	}
	return nil
}

func applyFormAction(r *http.Request, req *cv1.SubmitConnectorFormReq) bool {
	switch r.URL.Query().Get("action") {
	case "":
		return req.Loopback
	case "submit":
		return !req.Cancel && !req.RetryLaunch && !req.RetryIntake
	case "cancel", "retry-launch", "retry-intake":
		if len(req.Ciphertext) != 0 || req.AccountRef+req.ExternalRef != "" || req.Cancel || req.RetryLaunch || req.RetryIntake {
			return false
		}
		req.Cancel = r.URL.Query().Get("action") == "cancel"
		req.RetryLaunch = r.URL.Query().Get("action") == "retry-launch"
		req.RetryIntake = r.URL.Query().Get("action") == "retry-intake"
		return true
	}
	return false
}

func readFormStatus(w http.ResponseWriter, r *http.Request, host string,
	read func(context.Context, cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error)) {
	oauthBrowserHeaders(w)
	req := cv1.SubmitConnectorFormReq{Request: r.PathValue("request"), BrowserSession: browserSession(r), StatusOnly: true}
	if !strings.EqualFold(r.Host, host) || !cv1.ValidConnectorRequest(req.Request) || req.BrowserSession == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	writeFormView(w, r, req, read, false)
}

func readLoopbackFormStatus(w http.ResponseWriter, r *http.Request, origin string,
	read func(context.Context, cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error)) {
	oauthBrowserHeaders(w)
	req, status := readFormSubmission(w, r, origin)
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if !req.Loopback || req.BrowserTicket == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	req.StatusOnly = true
	writeFormView(w, r, req, read, false)
}
