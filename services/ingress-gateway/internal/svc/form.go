package svc

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	iv1 "github.com/letya999/h-hub/contracts/identity/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

//go:embed form.html
var formPage string

var form = template.Must(template.New("credential form").Parse(formPage))

func Mux(tokens *iv1.ServiceTokens, broker, origin string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpapi.WriteJSON(w, map[string]string{"status": "ok"})
	})
	loopback := ""
	parsed, err := cv1.ParseFormOrigin(origin)
	if err == nil && parsed.Scheme == "http" {
		loopback = strings.TrimSuffix(parsed.String(), "/")
	}
	mux.HandleFunc("GET /connector-form/{request}", func(w http.ResponseWriter, r *http.Request) {
		renderForm(w, r, loopback != "")
	})
	mux.HandleFunc("POST /connector-form/{request}/accounts", func(w http.ResponseWriter, r *http.Request) {
		formAccounts(w, r, loopback, func(ctx context.Context, req cv1.SubmitConnectorFormReq) (cv1.ConnectorFormAccounts, error) {
			wire, err := connectBroker(ctx, tokens, broker)
			if err != nil {
				return cv1.ConnectorFormAccounts{}, err
			}
			return (cv1.Client{T: wire}).ConnectorFormAccounts(ctx, req)
		})
	})
	mux.HandleFunc("POST /connector-form/{request}", func(w http.ResponseWriter, r *http.Request) {
		if oauthFormRequested(r) {
			startOAuthForm(w, r, loopback, func(ctx context.Context, req cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
				return forwardOAuthStart(ctx, tokens, broker, req)
			})
			return
		}
		submitForm(w, r, loopback, func(ctx context.Context, req cv1.SubmitConnectorFormReq) error {
			return forwardCredential(ctx, tokens, broker, req)
		})
	})
	if parsed != nil {
		mountOAuthReturn(mux, tokens, broker, parsed.Host)
	}
	return mux
}

func forwardCredential(ctx context.Context, tokens *iv1.ServiceTokens, broker string, req cv1.SubmitConnectorFormReq) error {
	wire, err := connectBroker(ctx, tokens, broker)
	if err != nil {
		return err
	}
	client := cv1.Client{T: wire}
	if _, err := client.SubmitConnectorForm(ctx, req); err != nil {
		return fmt.Errorf("submit verified form: %w", err)
	}
	return nil
}

func connectBroker(ctx context.Context, tokens *iv1.ServiceTokens, broker string) (cv1.HTTP, error) {
	token, err := tokens.Token(ctx, "credential-broker")
	if err != nil {
		return cv1.HTTP{}, fmt.Errorf("form service token: %w", err)
	}
	return cv1.HTTP{C: httpapi.NewClientTimeout(broker, token, brokerFormTimeout)}, nil
}

func renderForm(w http.ResponseWriter, r *http.Request, loopback bool) {
	fields := cv1.ConnectorFields(r.URL.Query().Get("fields"))
	if !cv1.ValidConnectorRequest(r.PathValue("request")) || fields == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	lang := locale.FromCode(r.URL.Query().Get("lang"))
	view := formLabels(lang, oauthFormRequested(r))
	if view.OAuth {
		fields = nil
	}
	nonce := rand.Text()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src https://telegram.org 'nonce-"+nonce+"'; "+
		"connect-src 'self'; form-action 'none'; base-uri 'none'; style-src 'nonce-"+nonce+"'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := form.Execute(w, map[string]any{
		"Nonce": nonce, "Language": string(lang), "Title": view.Title, "OAuth": view.OAuth, "OpenBrowser": view.OpenBrowser,
		"Submit": view.Submit, "Success": locale.T(lang, "form.accepted"), "Refused": view.Refused,
		"OpenTelegram": locale.T(lang, "form.telegram"),
		"Loopback":     loopback, "Fields": fields, "TokenLabel": locale.T(lang, "form.token"),
	}); err != nil {
		return // The client closed the response.
	}
}

func submitForm(w http.ResponseWriter, r *http.Request, loopback string, submit func(context.Context, cv1.SubmitConnectorFormReq) error) {
	w.Header().Set("Cache-Control", "no-store")
	req, status := readFormSubmission(w, r, loopback)
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	w.WriteHeader(formSubmissionStatus(submit(r.Context(), req)))
}

func formAccounts(w http.ResponseWriter, r *http.Request, loopback string,
	list func(context.Context, cv1.SubmitConnectorFormReq) (cv1.ConnectorFormAccounts, error)) {
	w.Header().Set("Cache-Control", "no-store")
	req, status := readFormSubmission(w, r, loopback)
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	out, err := list(r.Context(), req)
	if err != nil {
		w.WriteHeader(formSubmissionStatus(err))
		return
	}
	httpapi.WriteJSON(w, out)
}

func readFormSubmission(w http.ResponseWriter, r *http.Request, loopback string) (cv1.SubmitConnectorFormReq, int) {
	var req cv1.SubmitConnectorFormReq
	if !cv1.ValidConnectorRequest(r.PathValue("request")) || r.Header.Get("Content-Type") != "application/json" {
		return req, http.StatusBadRequest
	}
	body := http.MaxBytesReader(w, r.Body, 12<<10)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF || req.Request != "" {
		return req, http.StatusBadRequest
	}
	if req.BrowserTicket != "" && !sameLoopbackOrigin(r, loopback) {
		return req, http.StatusForbidden
	}
	req.Request = r.PathValue("request")
	return req, 0
}

func formSubmissionStatus(err error) int {
	if err == nil {
		return http.StatusNoContent
	}
	switch herrors.CodeOf(err) {
	case herrors.CodeInvalid, herrors.CodeForbidden, herrors.CodeNotFound:
		return http.StatusForbidden
	default:
		return http.StatusServiceUnavailable
	}
}

func sameLoopbackOrigin(r *http.Request, origin string) bool {
	return origin != "" && r.Header.Get("Origin") == origin && "http://"+r.Host == origin
}
