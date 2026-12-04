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
	"github.com/letya999/h-hub/shared/peertls"
)

//go:embed form.html
var formPage string

//go:embed form.js
var formScript string

//go:embed form_hpke.js
var formHPKE string

var form = template.Must(template.New("credential form").Parse(
	formPage + "{{define \"form-script\"}}" + formHPKE + "\n" + formScript + "{{end}}"))

func Mux(tokens *iv1.ServiceTokens, broker, origin string, peer *peertls.Identity) http.Handler {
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
	serveView := func(ctx context.Context, req cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error) {
		wire, err := connectBroker(ctx, tokens, broker, peer)
		if err != nil {
			return cv1.ConnectorFormView{}, err
		}
		return (cv1.Client{T: wire}).ConnectorFormView(ctx, req)
	}
	mux.HandleFunc("POST /connector-form/{request}/view", func(w http.ResponseWriter, r *http.Request) {
		viewForm(w, r, formOrigin, serveView)
	})
	mux.HandleFunc("GET /connector-form/{request}/status", func(w http.ResponseWriter, r *http.Request) {
		readFormStatus(w, r, parsed.Host, serveView)
	})
	mux.HandleFunc("POST /connector-form/{request}/status", func(w http.ResponseWriter, r *http.Request) {
		readLoopbackFormStatus(w, r, formOrigin, serveView)
	})
	mux.HandleFunc("POST /connector-form/{request}/accounts", func(w http.ResponseWriter, r *http.Request) {
		formAccounts(w, r, formOrigin, func(ctx context.Context, req cv1.SubmitConnectorFormReq) (cv1.ConnectorFormAccounts, error) {
			wire, err := connectBroker(ctx, tokens, broker, peer)
			if err != nil {
				return cv1.ConnectorFormAccounts{}, err
			}
			return (cv1.Client{T: wire}).ConnectorFormAccounts(ctx, req)
		})
	})
	mux.HandleFunc("POST /connector-form/{request}", func(w http.ResponseWriter, r *http.Request) {
		if oauthFormRequested(r) {
			startOAuthForm(w, r, formOrigin, func(ctx context.Context, req cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
				return forwardOAuthStart(ctx, tokens, broker, peer, req)
			})
			return
		}
		submitForm(w, r, formOrigin, func(ctx context.Context, req cv1.SubmitConnectorFormReq) error {
			return forwardCredential(ctx, tokens, broker, peer, req)
		})
	})
	mountOAuthReturn(mux, tokens, broker, parsed.Host, peer)
	return secureFormMux(mux, parsed)
}

func forwardCredential(ctx context.Context, tokens *iv1.ServiceTokens, broker string, peer *peertls.Identity, req cv1.SubmitConnectorFormReq) error {
	wire, err := connectBroker(ctx, tokens, broker, peer)
	if err != nil {
		return err
	}
	client := cv1.Client{T: wire}
	if _, err := client.SubmitConnectorForm(ctx, req); err != nil {
		return fmt.Errorf("submit verified form: %w", err)
	}
	return nil
}

func connectBroker(ctx context.Context, tokens *iv1.ServiceTokens, broker string, peer *peertls.Identity) (cv1.HTTP, error) {
	token, err := tokens.Token(ctx, "credential-broker")
	if err != nil {
		return cv1.HTTP{}, fmt.Errorf("form service token: %w", err)
	}
	if peer == nil {
		return cv1.HTTP{C: httpapi.NewClientTimeout(broker, token, brokerFormTimeout)}, nil
	}
	return cv1.HTTP{C: peer.Client(broker, "credential-broker", token, brokerFormTimeout)}, nil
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
		"connect-src 'self'; img-src data:; form-action 'none'; base-uri 'none'; frame-ancestors 'none'; style-src 'nonce-"+nonce+"'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := form.Execute(w, map[string]any{
		"Nonce": nonce, "Language": string(lang), "Loopback": loopback,
		"Title": locale.T(lang, "channel.credential-form-button"), "PairLabel": locale.T(lang, "form.pair-label"),
		"Open": locale.T(lang, "form.pair-open"), "Submit": locale.T(lang, "form.submit"),
		"Success": locale.T(lang, "form.accepted"), "Refused": locale.T(lang, "form.refused"),
		"OAuth": locale.T(lang, "form.oauth-start"), "Recipient": locale.T(lang, "form.recipient"),
		"Operation": locale.T(lang, "form.operation"), "NewAccount": locale.T(lang, "form.new-account"),
		"Received": locale.T(lang, "form.checking"), "Verified": locale.T(lang, "form.verified"),
		"Unavailable": locale.T(lang, "form.status-unavailable"), "Skip": locale.T(lang, "form.skip"),
		"Device": locale.T(lang, "form.device"), "Copy": locale.T(lang, "form.copy-code"), "Cancel": locale.T(lang, "form.cancel"),
		"Waiting": locale.T(lang, "form.oauth-waiting"), "NewCode": locale.T(lang, "form.new-code"),
		"Uncertain": locale.T(lang, "form.oauth-uncertain"),
		"Replace":   locale.T(lang, "form.replace"), "Retained": locale.T(lang, "form.retained"),
		"Connected": locale.T(lang, "form.connected"), "LaunchFailed": locale.T(lang, "form.launch-failed"),
		"RetryLaunch": locale.T(lang, "form.retry-launch"), "RetryCheck": locale.T(lang, "form.retry-check"), "RetryLogin": locale.T(lang, "form.retry-login"),
		"Rights": locale.T(lang, "form.rights"), "AccountLabel": locale.T(lang, "form.account-verified"),
		"Deadline": locale.T(lang, "form.deadline"), "Resume": locale.T(lang, "form.resume"),
		"ProviderName": locale.T(lang, "form.provider-name"), "RecipientWarning": locale.T(lang, "form.recipient-warning"),
		"ConfirmRecipient": locale.T(lang, "form.confirm-recipient"),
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
	if req.Loopback == (req.BrowserTicket == "") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !req.Loopback {
		req.BeginBrowser = true
		req.BrowserSession = browserSession(r)
		if req.BrowserSession == "" {
			req.BrowserSession = rand.Text()
		}
	}
	writeFormView(w, r, req, read, !req.Loopback)
}

func writeFormView(w http.ResponseWriter, r *http.Request, req cv1.SubmitConnectorFormReq,
	read func(context.Context, cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, error), paired bool) {
	out, err := read(r.Context(), req)
	if err != nil {
		w.WriteHeader(formSubmissionStatus(err))
		return
	}
	lang := locale.FromCode(r.URL.Query().Get("lang"))
	labels := make(map[string]string, len(out.Fields))
	help := make(map[string]string)
	for _, field := range out.Fields {
		labels[field.ID] = field.Label.In(lang)
		if text := field.Help.In(lang); text != "" {
			help[field.ID] = text
		}
	}
	if paired {
		setBrowserCookie(w, req, out.Snapshot.ExpiresAt)
	}
	out.Snapshot.Actions = credentialFormActions(out)
	httpapi.WriteJSON(w, struct {
		cv1.ConnectorFormView
		Labels map[string]string
		Help   map[string]string `json:",omitempty"`
		CSRF   string            `json:",omitempty"`
		QR     string            `json:",omitempty"`
		Reason string            `json:",omitempty"`
	}{out, labels, help, formCSRF(req.Request, req.BrowserSession), deviceQR(out.Snapshot.Device), formReason(lang, out)})
}

func formReason(lang locale.Lang, form cv1.ConnectorFormView) string {
	switch form.Snapshot.Reason {
	case "oauth-uncertain":
		return locale.T(lang, "form.oauth-uncertain")
	case "needs-field":
		return locale.T(lang, "form.needs-field", "field", form.Snapshot.Needed)
	case "account-mismatch", "insufficient-rights", "review-required", "unavailable", "uncertain", "rejected":
		return locale.T(lang, "form.result."+form.Snapshot.Reason)
	default:
		return ""
	}
}

func submitForm(w http.ResponseWriter, r *http.Request, loopback string, submit func(context.Context, cv1.SubmitConnectorFormReq) error) {
	w.Header().Set("Cache-Control", "no-store")
	req, status := readFormSubmission(w, r, loopback)
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if !authorizeFormMutation(r, &req) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !applyFormAction(r, &req) {
		w.WriteHeader(http.StatusBadRequest)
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
	if !authorizeFormMutation(r, &req) {
		w.WriteHeader(http.StatusForbidden)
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
		Cancel                                 bool
		RetryLaunch                            bool
		ConfirmRecipient                       bool
		Revision, ActivationRevision           int64
	}
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		return req, http.StatusBadRequest
	}
	if len(input.BrowserTicket) > 64 {
		return req, http.StatusForbidden
	}
	return cv1.SubmitConnectorFormReq{Request: r.PathValue("request"), Loopback: strings.HasPrefix(origin, "http://"),
		BrowserTicket: input.BrowserTicket, AccountRef: input.AccountRef, ExternalRef: input.ExternalRef,
		Ciphertext: input.Ciphertext, Cancel: input.Cancel, RetryLaunch: input.RetryLaunch, Revision: input.Revision,
		ConfirmRecipient: input.ConfirmRecipient, ActivationRevision: input.ActivationRevision}, 0
}

func formSubmissionStatus(err error) int {
	if err == nil {
		return http.StatusNoContent
	}
	switch herrors.CodeOf(err) {
	case herrors.CodeInvalid, herrors.CodeForbidden, herrors.CodeNotFound:
		return http.StatusForbidden
	case herrors.CodeConflict, herrors.CodeStale:
		return http.StatusConflict
	default:
		return http.StatusServiceUnavailable
	}
}
