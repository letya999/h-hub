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
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

const brokerFormTimeout = 22 * time.Second
const oauthFinished = "/connector-oauth/finished"

type formView struct {
	OAuth                               bool
	Title, Submit, Refused, OpenBrowser string
}

func oauthFormRequested(r *http.Request) bool { return r.URL.Query().Get("flow") == "oauth" }

func formLabels(lang locale.Lang, oauth bool) formView {
	if oauth {
		return formView{OAuth: true, Title: locale.T(lang, "form.oauth-start"), Submit: locale.T(lang, "form.oauth-start"),
			Refused: locale.T(lang, "form.oauth-refused"), OpenBrowser: locale.T(lang, "form.oauth-browser")}
	}
	return formView{Title: locale.T(lang, "channel.credential-form-button"), Submit: locale.T(lang, "form.submit"),
		Refused: locale.T(lang, "form.refused")}
}

func forwardOAuthStart(ctx context.Context, tokens *iv1.ServiceTokens, broker string, in cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
	wire, err := connectBroker(ctx, tokens, broker)
	if err != nil {
		return cv1.StartConnectorOAuthResp{}, err
	}
	return wire.StartConnectorOAuth(ctx, in) //nolint:wrapcheck // preserve the broker refusal code
}

func startOAuthForm(w http.ResponseWriter, r *http.Request, loopback string, start func(context.Context, cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error)) {
	oauthBrowserHeaders(w)
	req, status := readFormSubmission(w, r, loopback)
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if req.Value != "" || len(req.Fields) != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	res, err := start(r.Context(), cv1.StartConnectorOAuthReq{Request: req.Request, InitData: req.InitData, BrowserTicket: req.BrowserTicket})
	if err != nil {
		w.WriteHeader(formSubmissionStatus(err))
		return
	}
	authorize, err := url.Parse(res.AuthorizationURL)
	if err != nil || !validAuthorizationURL(authorize, loopback) {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	httpapi.WriteJSON(w, res)
}

func validAuthorizationURL(u *url.URL, loopback string) bool {
	if u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || loopback != "" && cv1.LocalOAuthOrigin(u)
}

func mountOAuthReturn(mux *http.ServeMux, tokens *iv1.ServiceTokens, broker, host string) {
	mux.HandleFunc("GET "+ev1.OAuthCallbackRoute, func(w http.ResponseWriter, r *http.Request) {
		finishOAuth(w, r, host, func(ctx context.Context, callback cv1.CompleteConnectorOAuthReq) error {
			wire, err := connectBroker(ctx, tokens, broker)
			if err != nil {
				return err
			}
			_, err = wire.CompleteConnectorOAuth(ctx, callback)
			return err //nolint:wrapcheck // keep the broker refusal code
		})
	})
	mux.HandleFunc("GET "+oauthFinished, renderOAuthResult)
}

func finishOAuth(w http.ResponseWriter, r *http.Request, host string, complete func(context.Context, cv1.CompleteConnectorOAuthReq) error) {
	oauthBrowserHeaders(w)
	if !strings.EqualFold(r.Host, host) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	result := "refused"
	if err == nil && len(r.URL.RawQuery) <= 16<<10 && len(q["error"]) == 0 && len(q["state"]) == 1 && len(q["code"]) == 1 && len(q["iss"]) <= 1 {
		callback := cv1.CompleteConnectorOAuthReq{State: q.Get("state"), Code: q.Get("code"), Issuer: q.Get("iss")}
		if err := complete(r.Context(), callback); err == nil {
			result = "accepted"
		}
	}
	http.Redirect(w, r, oauthFinished+"?result="+result, http.StatusSeeOther)
}

func renderOAuthResult(w http.ResponseWriter, r *http.Request) {
	oauthBrowserHeaders(w)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	lang, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	key := "form.oauth-refused"
	if r.URL.Query().Get("result") == "accepted" {
		key = "form.oauth-accepted"
	}
	if _, err := fmt.Fprintln(w, locale.T(locale.FromCode(lang), key)); err != nil {
		return // Browser closed the result page.
	}
}

func oauthBrowserHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}
