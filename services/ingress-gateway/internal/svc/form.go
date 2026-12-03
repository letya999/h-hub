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

//go:embed form.js
var formScript string

//go:embed form_hpke.js
var formHPKE string

var form = template.Must(template.New("credential form").Parse(
	formPage + "{{define \"form-script\"}}" + formHPKE + "\n" + formScript + "{{end}}"))

func Mux(tokens *iv1.ServiceTokens, broker, origin string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpapi.WriteJSON(w, map[string]string{"status": "ok"})
	})
	parsed, err := cv1.ParseFormOrigin(origin)
	if err != nil {
		return mux
	}
	formOrigin := strings.TrimSuffix(parsed.String(), "/")
	mux.HandleFunc("GET /connector-form/{request}", func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Host, parsed.Host) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		renderForm(w, r, parsed.Scheme == "http")
	})
	mux.HandleFunc("POST /connector-form/{request}/view", func(w http.ResponseWriter, r *http.Request) {
		viewForm(w, r, formOrigin, func(ctx context.Context, req cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error) {
			wire, err := connectBroker(ctx, tokens, broker)
			if err != nil {
				return cv1.ConnectorFormView{}, err
			}
			return (cv1.Client{T: wire}).ConnectorFormView(ctx, req)
		})
	})
	mux.HandleFunc("POST /connector-form/{request}/accounts", func(w http.ResponseWriter, r *http.Request) {
		formAccounts(w, r, formOrigin, func(ctx context.Context, req cv1.SubmitConnectorFormReq) (cv1.ConnectorFormAccounts, error) {
			wire, err := connectBroker(ctx, tokens, broker)
			if err != nil {
				return cv1.ConnectorFormAccounts{}, err
			}
			return (cv1.Client{T: wire}).ConnectorFormAccounts(ctx, req)
		})
	})
	mux.HandleFunc("POST /connector-form/{request}", func(w http.ResponseWriter, r *http.Request) {
		if oauthFormRequested(r) {
			startOAuthForm(w, r, formOrigin, func(ctx context.Context, req cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
				return forwardOAuthStart(ctx, tokens, broker, req)
			})
			return
		}
		submitForm(w, r, formOrigin, func(ctx context.Context, req cv1.SubmitConnectorFormReq) error {
			return forwardCredential(ctx, tokens, broker, req)
		})
	})
	mountOAuthReturn(mux, tokens, broker, parsed.Host)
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
	if !cv1.ValidConnectorRequest(r.PathValue("request")) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	lang := locale.FromCode(r.URL.Query().Get("lang"))
	nonce := rand.Text()
	oauthBrowserHeaders(w)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; "+
		"connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'; style-src 'nonce-"+nonce+"'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := form.Execute(w, map[string]any{
		"Nonce": nonce, "Language": string(lang), "Loopback": loopback,
		"Title": locale.T(lang, "channel.credential-form-button"), "PairLabel": locale.T(lang, "form.pair-label"),
		"Open": locale.T(lang, "form.pair-open"), "Submit": locale.T(lang, "form.submit"),
		"Success": locale.T(lang, "form.accepted"), "Refused": locale.T(lang, "form.refused"),
		"OAuth": locale.T(lang, "form.oauth-start"), "Recipient": locale.T(lang, "form.recipient"),
		"Operation": locale.T(lang, "form.operation"), "NewAccount": locale.T(lang, "form.new-account"),
	}); err != nil {
		return // The client closed the response.
	}
}

func viewForm(w http.ResponseWriter, r *http.Request, origin string,
	read func(context.Context, cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error)) {
	oauthBrowserHeaders(w)
	req, status := readFormSubmission(w, r, origin)
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	out, err := read(r.Context(), req)
	if err != nil {
		w.WriteHeader(formSubmissionStatus(err))
		return
	}
	lang := locale.FromCode(r.URL.Query().Get("lang"))
	labels := make(map[string]string, len(out.Fields))
	for _, field := range out.Fields {
		labels[field.ID] = locale.T(lang, field.LabelKey, "field", field.ID)
	}
	httpapi.WriteJSON(w, struct {
		cv1.ConnectorFormView
		Labels map[string]string
	}{out, labels})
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

func readFormSubmission(w http.ResponseWriter, r *http.Request, origin string) (cv1.SubmitConnectorFormReq, int) {
	var req cv1.SubmitConnectorFormReq
	if !cv1.ValidConnectorRequest(r.PathValue("request")) || r.Header.Get("Content-Type") != "application/json" {
		return req, http.StatusBadRequest
	}
	if r.Header.Get("Origin") != origin || !strings.HasSuffix(origin, "://"+r.Host) {
		return req, http.StatusForbidden
	}
	body := http.MaxBytesReader(w, r.Body, httpapi.MaxBody)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var input struct {
		BrowserTicket, AccountRef, ExternalRef string
		Ciphertext                             []byte
	}
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		return req, http.StatusBadRequest
	}
	if input.BrowserTicket == "" || len(input.BrowserTicket) > 64 {
		return req, http.StatusForbidden
	}
	return cv1.SubmitConnectorFormReq{Request: r.PathValue("request"), Loopback: strings.HasPrefix(origin, "http://"),
		BrowserTicket: input.BrowserTicket, AccountRef: input.AccountRef, ExternalRef: input.ExternalRef,
		Ciphertext: input.Ciphertext}, 0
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
