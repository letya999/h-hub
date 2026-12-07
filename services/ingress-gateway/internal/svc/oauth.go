package svc

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	iv1 "github.com/letya999/h-hub/contracts/identity/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/peertls"
)

const brokerFormTimeout = 22 * time.Second
const oauthFinished = "/connector-oauth/finished"

func oauthFormRequested(r *http.Request) bool {
	q := r.URL.Query()
	return q.Get("action") == "authorization-code" || q.Get("action") == "device" || q.Get("flow") == "oauth"
}

func forwardOAuthStart(ctx context.Context, tokens *iv1.ServiceTokens, broker string, peer *peertls.Identity, in cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
	wire, err := connectBroker(ctx, tokens, broker, peer)
	if err != nil {
		return cv1.StartConnectorOAuthResp{}, err
	}
	wrappedValue, operationErr := wire.StartConnectorOAuth(ctx, in)
	return wrappedValue, herrors.Context("forward oauth start", operationErr)
}

func startOAuthForm(w http.ResponseWriter, r *http.Request, loopback string, start func(context.Context, cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error)) {
	oauthBrowserHeaders(w)
	req, status := readOAuthStart(w, r, loopback)
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	res, err := start(r.Context(), req)
	if err != nil {
		w.WriteHeader(formSubmissionStatus(err))
		return
	}
	if req.Mode == "device" && res.Device != nil && res.AuthorizationURL == "" {
		httpapi.WriteJSON(w, res)
		return
	}
	authorize, err := url.Parse(res.AuthorizationURL)
	if err != nil || !validAuthorizationURL(authorize, loopback) {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	httpapi.WriteJSON(w, res)
}

func readOAuthStart(w http.ResponseWriter, r *http.Request, loopback string) (cv1.StartConnectorOAuthReq, int) {
	var out cv1.StartConnectorOAuthReq
	req, status := readFormSubmission(w, r, loopback)
	if status != 0 {
		return out, status
	}
	if len(req.Ciphertext) != 0 || req.AccountRef != "" || req.ExternalRef != "" || req.Cancel || req.RetryLaunch {
		return out, http.StatusBadRequest
	}
	if !authorizeFormMutation(r, &req) {
		return out, http.StatusForbidden
	}
	mode, ok := oauthStartMode(r, req.Loopback)
	if !ok {
		return out, http.StatusBadRequest
	}
	return cv1.StartConnectorOAuthReq{Request: req.Request, BrowserTicket: req.BrowserTicket,
		BrowserSession: req.BrowserSession, Loopback: req.Loopback, Mode: mode, Revision: req.Revision}, 0
}

func oauthStartMode(r *http.Request, loopback bool) (string, bool) {
	query := r.URL.Query()
	if action := query.Get("action"); action != "" {
		return action, action == "authorization-code" || action == "device"
	}
	mode := query.Get("mode")
	return mode, loopback && (mode == "" || mode == "authorization-code" || mode == "device")
}

func validAuthorizationURL(u *url.URL, loopback string) bool {
	if u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || strings.HasPrefix(loopback, "http://") && cv1.LocalOAuthOrigin(u)
}

func mountOAuthReturn(mux *http.ServeMux, tokens *iv1.ServiceTokens, broker, host string, peer *peertls.Identity) {
	callback := func(w http.ResponseWriter, r *http.Request) {
		finishOAuth(w, r, host, func(ctx context.Context, callback cv1.CompleteConnectorOAuthReq) (cv1.ConnectorFormState, error) {
			wire, err := connectBroker(ctx, tokens, broker, peer)
			if err != nil {
				return cv1.ConnectorFormState{}, err
			}
			return wire.CompleteConnectorOAuth(ctx, callback)
		})
	}
	mux.HandleFunc("GET "+ev1.OAuthCallbackRoute, callback)
	mux.HandleFunc("POST "+ev1.OAuthCallbackRoute, callback)
	mux.HandleFunc("GET "+oauthFinished, renderOAuthResult)
}

func finishOAuth(w http.ResponseWriter, r *http.Request, host string,
	complete func(context.Context, cv1.CompleteConnectorOAuthReq) (cv1.ConnectorFormState, error)) {
	oauthBrowserHeaders(w)
	if !strings.EqualFold(r.Host, host) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	target := oauthFinished
	if callback, ok := parseOAuthReturn(w, r); ok {
		state, err := complete(r.Context(), callback)
		if err == nil && cv1.ValidConnectorRequest(state.Request) {
			target = "/connector-form/" + state.Request
		}
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func parseOAuthReturn(w http.ResponseWriter, r *http.Request) (cv1.CompleteConnectorOAuthReq, bool) {
	q, ok := oauthReturnValues(w, r)
	if !ok || len(q["state"]) != 1 || len(q["iss"]) > 1 || len(q["code"])+len(q["error"]) != 1 {
		return cv1.CompleteConnectorOAuthReq{}, false
	}
	return cv1.CompleteConnectorOAuthReq{State: q.Get("state"), Code: q.Get("code"), Issuer: q.Get("iss"),
		Method: r.Method, Failure: q.Get("error")}, true
}

func oauthReturnValues(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	const max = 16 << 10
	if r.Method == http.MethodGet {
		q, err := url.ParseQuery(r.URL.RawQuery)
		return q, err == nil && len(r.URL.RawQuery) <= max
	}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, max)
	err := r.ParseForm()
	return r.PostForm, err == nil
}

func renderOAuthResult(w http.ResponseWriter, r *http.Request) {
	oauthBrowserHeaders(w)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	lang, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	if _, err := fmt.Fprintln(w, locale.T(locale.FromCode(lang), "form.oauth-return")); err != nil {
		return // Browser closed the result page.
	}
}

func oauthBrowserHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}
