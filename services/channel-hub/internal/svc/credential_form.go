package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

func validCredentialForm(r cv1.DeliverRequestReq) bool {
	return r.Form != nil && r.Form.Valid() && r.Form.Owner == r.Owner && r.Request == cv1.CredentialFormPrefix+r.Form.Request &&
		(r.OAuth == nil || r.Form.Fields == "" && r.Form.Scope == r.OAuth.Scope())
}

func (o *requestOps) prepareFormDelivery(ctx context.Context, tx *sql.Tx, t reqTarget, r *cv1.DeliverRequestReq) (string, error) {
	if r.Kind != cv1.CredentialFormKind {
		return "", nil
	}
	id, err := existingFormDelivery(ctx, tx, r.Request)
	if id != "" || err != nil {
		return id, err
	}
	return "", o.prepareCredentialForm(ctx, t, r)
}

func (o *requestOps) prepareCredentialForm(ctx context.Context, t reqTarget, r *cv1.DeliverRequestReq) error {
	origin, err := credv1.ParseFormOrigin(o.deps.FormOrigin)
	if err != nil {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	open := credv1.OpenConnectorFormReq{Binding: *r.Form, Plan: r.FormPlan, ExpiresAt: r.Deadline, Loopback: origin.Scheme == "http", OAuth: r.OAuth}
	if t.channel != "telegram" && (t.channel != "mock" || t.external == "" || !open.Loopback) {
		return herrors.New(herrors.CodeForbidden, "err.request-addressee")
	}
	broker, err := o.brokerClient(ctx)
	if err != nil {
		return err
	}
	if t.channel == "telegram" {
		open.UserID, err = telegramFormUser(t, o.deps.TG != nil)
		if err != nil {
			return err
		}
		open.BotID, err = credentialFormBot(ctx, broker)
		if err != nil {
			return err
		}
	}
	if r.OAuth != nil {
		open.Callback = origin.JoinPath(credv1.ConnectorOAuthCallback).String()
	}
	form, err := broker.OpenConnectorForm(ctx, open)
	if err != nil {
		return fmt.Errorf("open credential form: %w", err)
	}
	lang := locale.FromText(r.Prompt, locale.EN)
	r.Options = credentialFormOptions(origin, lang, *r, form.BrowserTicket)
	return nil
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
	link.Fragment = ticket
	query := url.Values{"lang": {string(lang)}}
	if r.Form.Fields != "" {
		query.Set("fields", r.Form.Fields)
	}
	button := "channel.credential-form-button"
	if r.OAuth != nil {
		query.Set("flow", "oauth")
		button = "channel.connector-oauth-button"
	}
	link.RawQuery = query.Encode()
	return []string{locale.T(lang, button), link.String()}
}

func credentialFormBot(ctx context.Context, broker *credv1.Client) (int64, error) {
	lease, err := broker.Acquire(ctx, credv1.AcquireReq{Ref: telegramTokenRef})
	if err != nil {
		return 0, fmt.Errorf("identify credential form bot: %w", err)
	}
	botText, _, _ := strings.Cut(lease.Fields["value"], ":")
	bot, parseErr := strconv.ParseInt(botText, 10, 64)
	_, err = broker.Revoke(context.WithoutCancel(ctx), credv1.RevokeReq{Lease: lease.Lease})
	if err != nil {
		return 0, fmt.Errorf("revoke form bot lease: %w", err)
	}
	if parseErr != nil || bot <= 0 {
		return 0, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return bot, nil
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
