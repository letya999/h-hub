package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

func validCredentialForm(r cv1.DeliverRequestReq) bool {
	return r.Pairing == nil && r.AccountReview == nil && validFormAddressee(r) && r.Request == cv1.CredentialFormPrefix+r.Form.Request &&
		(r.OAuth == nil || r.Form.Fields == "" && r.Form.Scope == r.OAuth.Scope())
}

func validFormAddressee(r cv1.DeliverRequestReq) bool {
	return r.Form != nil && r.Form.Valid() && r.Form.Owner == r.Owner
}

func credentialTarget(t reqTarget, r cv1.DeliverRequestReq, telegramEnabled bool) (reqTarget, string, error) {
	if r.Form == nil {
		return t, "", nil
	}
	if t.channel == "telegram" {
		if _, err := telegramFormUser(t, telegramEnabled); err != nil {
			return t, "", err
		}
		t.external = t.chat
	} else if r.Pairing != nil || r.AccountReview != nil {
		return t, "", herrors.New(herrors.CodeForbidden, "err.request-addressee")
	}
	return t, r.Form.Space, nil
}

func (o *requestOps) prepareFormDelivery(ctx context.Context, tx *sql.Tx, t reqTarget, r *cv1.DeliverRequestReq) (string, error) {
	if r.Form == nil {
		return "", nil
	}
	id, err := existingFormDelivery(ctx, tx, r.Request)
	if id != "" || err != nil {
		return id, err
	}
	if r.Kind == cv1.CredentialFormKind {
		return "", o.prepareCredentialForm(ctx, t, r)
	}
	return "", nil
}

func (o *requestOps) prepareCredentialForm(ctx context.Context, t reqTarget, r *cv1.DeliverRequestReq) error {
	origin, err := credv1.ParseFormOrigin(o.deps.FormOrigin)
	if err != nil {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	open := credv1.OpenConnectorFormReq{Binding: *r.Form, Plan: r.FormPlan, Definition: r.FormDefinition,
		Principal: t.principal, ExpiresAt: r.Deadline, Loopback: origin.Scheme == "http", OAuth: r.OAuth}
	if !credentialFormChannel(t, open.Loopback) {
		return herrors.New(herrors.CodeForbidden, "err.request-addressee")
	}
	broker, err := o.brokerClient(ctx, o.deps.BrokerPeer)
	if err != nil {
		return err
	}
	if r.OAuth != nil {
		open.Callback = origin.JoinPath(credv1.ConnectorOAuthCallback).String()
	}
	form, err := broker.OpenConnectorForm(ctx, open)
	if err != nil {
		return fmt.Errorf("open credential form: %w", err)
	}
	if form.ExpiresAt > 0 {
		r.Deadline = form.ExpiresAt
	}
	describeCredentialForm(origin, r, form.BrowserTicket)
	return nil
}

func credentialFormChannel(t reqTarget, loopback bool) bool {
	if loopback {
		return t.channel == "mock" && t.external != ""
	}
	return t.channel == "telegram"
}

func describeCredentialForm(origin *url.URL, r *cv1.DeliverRequestReq, ticket string) {
	lang := locale.FromText(r.Prompt, locale.EN)
	r.Options = credentialFormOptions(origin, lang, *r, ticket)
}

func telegramFormUser(t reqTarget, enabled bool) (int64, error) {
	user, err := strconv.ParseInt(t.chat, 10, 64)
	if err != nil || user <= 0 || t.topic != "" || !enabled {
		return 0, herrors.New(herrors.CodeForbidden, "err.request-addressee")
	}
	return user, nil
}

func credentialFormOptions(origin *url.URL, lang locale.Lang, r cv1.DeliverRequestReq, ticket string) []string {
	link := origin.JoinPath("connector-form", r.Form.Request)
	if origin.Scheme == "http" {
		link.Fragment = ticket
	}
	query := url.Values{"lang": {string(lang)}}
	button := "channel.credential-form-button"
	if r.OAuth != nil {
		button = "channel.connector-oauth-button"
	}
	link.RawQuery = query.Encode()
	return []string{locale.T(lang, button), link.String()}
}

func existingFormDelivery(ctx context.Context, tx *sql.Tx, request string) (string, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, request); err != nil {
		return "", fmt.Errorf("lock credential form delivery: %w", err)
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT delivery_id FROM request_links WHERE request_id=$1`, request).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load credential form delivery: %w", err)
	}
	return id, nil
}
