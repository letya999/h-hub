package svc

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const connectorSealPurpose = "connector-user-credential"

type connectorForm struct {
	binding                  cv1.ConnectorBinding
	user, bot, expires       int64
	state                    string
	sealed, ticket           []byte
	oauthProfile, oauthLogin []byte
}

type connectorFormOps struct{ *Server }

func (s connectorFormOps) connectorForms() cv1.ConnectorFormHandlers {
	return cv1.ConnectorFormHandlers{Open: s.openConnectorForm, Submit: s.submitConnectorForm,
		State: s.connectorFormState, Settle: s.settleConnectorForm, Forget: s.forgetConnectorCredential, Acquire: s.acquireConnector}
}

type connectorFormReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s connectorFormOps) loadConnectorForm(ctx context.Context, request string) (connectorForm, error) {
	return readConnectorForm(ctx, s.db, request)
}

func readConnectorForm(ctx context.Context, db connectorFormReader, request string) (connectorForm, error) {
	f := connectorForm{binding: cv1.ConnectorBinding{Request: request}}
	err := db.QueryRowContext(ctx, `SELECT owner,space,recipe,repository,fields,telegram_user,telegram_bot,expires_at,
		CASE WHEN closed_at IS NOT NULL THEN 'rejected' WHEN verified_at IS NOT NULL THEN 'ready'
			WHEN submitted_at IS NOT NULL THEN 'pending' ELSE 'open' END,sealed,browser_ticket,oauth_profile,oauth_login
		FROM connector_forms WHERE request=$1`, request).Scan(&f.binding.Owner, &f.binding.Space, &f.binding.Recipe,
		&f.binding.Scope, &f.binding.Fields, &f.user, &f.bot, &f.expires, &f.state, &f.sealed, &f.ticket, &f.oauthProfile, &f.oauthLogin)
	if errors.Is(err, sql.ErrNoRows) {
		return f, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return f, fmt.Errorf("load credential form: %w", err)
	}
	return f, nil
}

func (s connectorFormOps) openConnectorForm(ctx context.Context, r cv1.OpenConnectorFormReq) (cv1.OpenConnectorFormResp, error) {
	var out cv1.OpenConnectorFormResp
	now := s.deps.Now()
	if !validConnectorFormOpening(r, now) {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	ticket, err := s.newBrowserTicket(r)
	if err != nil {
		return out, err
	}
	profile, err := encodeOAuthForm(r)
	if err != nil {
		return out, err
	}
	b := r.Binding
	if err := s.recordConnectorForm(ctx, r, ticket, profile); err != nil {
		return out, err
	}
	f, err := s.loadConnectorForm(ctx, b.Request)
	if err != nil {
		return out, err
	}
	if !f.matchesOpen(r, profile) {
		return out, herrors.New(herrors.CodeConflict, "err.stale")
	}
	return s.openedBrowserForm(r, f, now)
}

func validConnectorFormOpening(r cv1.OpenConnectorFormReq, now time.Time) bool {
	telegram := r.UserID > 0 && r.BotID > 0
	privateBrowser := r.Loopback && r.UserID == 0 && r.BotID == 0
	return r.Binding.Valid() && (telegram || privateBrowser) &&
		r.ExpiresAt > now.Unix() && r.ExpiresAt <= now.Add(10*time.Minute).Unix()
}

func (f connectorForm) matchesOpen(r cv1.OpenConnectorFormReq, profile []byte) bool {
	return f.binding == r.Binding && f.user == r.UserID && f.bot == r.BotID && f.expires == r.ExpiresAt && bytes.Equal(f.oauthProfile, profile)
}

func (f connectorForm) status(now time.Time) cv1.ConnectorFormState {
	if (f.state == "open" || f.state == "pending") && f.expires <= now.Unix() {
		return cv1.ConnectorFormState{State: "expired"}
	}
	return cv1.ConnectorFormState{State: f.state}
}

func (s connectorFormOps) boundConnectorForm(ctx context.Context, b cv1.ConnectorBinding) (connectorForm, error) {
	f, err := s.loadConnectorForm(ctx, b.Request)
	if err != nil {
		return f, err
	}
	if f.binding != b {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return f, nil
}

func (s connectorFormOps) connectorFormState(ctx context.Context, b cv1.ConnectorBinding) (cv1.ConnectorFormState, error) {
	f, err := s.boundConnectorForm(ctx, b)
	return f.status(s.deps.Now()), err
}

func (s connectorFormOps) submitConnectorForm(ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	return s.submitTelegramForm(ctx, r, telegramPublicKey())
}

func (s connectorFormOps) submitTelegramForm(ctx context.Context, r cv1.SubmitConnectorFormReq, key ed25519.PublicKey) (cv1.ConnectorFormState, error) {
	var out cv1.ConnectorFormState
	if !cv1.ValidConnectorRequest(r.Request) {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	f, err := s.loadConnectorForm(ctx, r.Request)
	now := s.deps.Now()
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return out, err
	}
	if len(f.oauthProfile) != 0 || f.expires <= now.Unix() || !s.verifyFormProof(r, f, now, key) {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if f.state != "open" {
		return f.status(now), nil
	}
	data, err := encodeConnectorInput(f.binding, r)
	if err != nil {
		return out, err
	}
	blob, err := s.deps.Sealer.Seal(connectorSealPurpose, f.binding.Request, data)
	if err != nil {
		return out, fmt.Errorf("seal user credential: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE connector_forms SET submitted_at=?3,sealed=?2
		WHERE request=?1 AND oauth_profile IS NULL AND submitted_at IS NULL AND closed_at IS NULL AND expires_at>?3`, r.Request, blob, now.Unix()); err != nil {
		return out, fmt.Errorf("consume credential pairing: %w", err)
	}
	return s.connectorFormState(ctx, f.binding)
}

func encodeConnectorInput(b cv1.ConnectorBinding, r cv1.SubmitConnectorFormReq) ([]byte, error) {
	fields := cv1.ConnectorFields(b.Fields)
	values := r.Fields
	if r.Value != "" && (b.Fields != "" || len(values) != 0) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if b.Fields == "" && r.Value != "" && len(values) == 0 {
		values = map[string]string{"value": r.Value}
	}
	if len(values) != len(fields) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	for _, field := range fields {
		if !validConnectorValue(values[field]) {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
	}
	if b.Fields == "" {
		return []byte(values["value"]), nil
	}
	return json.Marshal(values) //nolint:wrapcheck // a bounded map of strings has no marshal failure
}

func validConnectorValue(value string) bool {
	return len(value) > 0 && len(value) <= 2048 && !strings.ContainsAny(value, "\r\n\x00")
}

func (s connectorFormOps) settleConnectorForm(ctx context.Context, r cv1.SettleConnectorFormReq) (cv1.ConnectorFormState, error) {
	f, err := s.boundConnectorForm(ctx, r.Binding)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	now := s.deps.Now()
	if f.state == "ready" && !r.Verified {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if f.state == "open" && r.Verified {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if !r.Verified || (f.state != "ready" && f.expires <= now.Unix()) {
		return s.forgetConnectorCredential(ctx, r.Binding)
	}
	_, err = s.db.ExecContext(ctx, `UPDATE connector_forms SET verified_at=?2
		WHERE request=?1 AND submitted_at IS NOT NULL AND verified_at IS NULL AND closed_at IS NULL AND expires_at>?2`,
		r.Binding.Request, now.Unix())
	if err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("settle credential binding: %w", err)
	}
	return s.connectorFormState(ctx, r.Binding)
}

func (s connectorFormOps) acquireConnector(ctx context.Context, r cv1.AcquireConnectorReq) (cv1.AcquireResp, error) {
	f, err := s.boundConnectorForm(ctx, r.Binding)
	if err != nil {
		return cv1.AcquireResp{}, err
	}
	now := s.deps.Now()
	state := f.status(now).State
	if r.Verify && state != "pending" || !r.Verify && state != "ready" {
		if !r.Verify && state == "rejected" && len(f.oauthProfile) != 0 {
			return cv1.AcquireResp{}, oauthSignInAgain()
		}
		return cv1.AcquireResp{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	fields, err := s.readConnectorAccess(ctx, f, r.Verify)
	if err != nil {
		return cv1.AcquireResp{}, err
	}
	ref := "cred://connector/" + f.binding.Request
	id, exp := s.leases.issue(ref, actorOf(ctx), s.deps.Now())
	if err := s.auditConnectorLease(ctx, ref, id); err != nil {
		s.leases.take(id, actorOf(ctx), now)
		return cv1.AcquireResp{}, err
	}
	return cv1.AcquireResp{Lease: id, ExpiresAt: exp, Fields: fields}, nil
}

func (s connectorFormOps) readConnectorAccess(ctx context.Context, f connectorForm, verify bool) (map[string]string, error) {
	if len(f.oauthProfile) != 0 {
		value, err := (connectorOAuthOps{s}).oauthLeaseToken(ctx, f, verify)
		if err != nil {
			return nil, err
		}
		return map[string]string{"value": value}, nil
	}
	plain, err := s.deps.Sealer.Open(connectorSealPurpose, f.binding.Request, f.sealed)
	if err != nil {
		return nil, fmt.Errorf("open user credential: %w", err)
	}
	return connectorLeaseFields(f, plain)
}

func (s connectorFormOps) forgetConnectorCredential(ctx context.Context, binding cv1.ConnectorBinding) (cv1.ConnectorFormState, error) {
	if !binding.Valid() {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	// A close can race the first delivery. Reserve the request as closed
	// even when the channel hasn't opened its form yet.
	res, err := s.db.ExecContext(ctx, `INSERT INTO connector_forms
		(request,owner,space,recipe,repository,telegram_user,telegram_bot,expires_at,closed_at,fields)
		VALUES(?1,?2,?3,?4,?5,0,0,0,?6,?7) ON CONFLICT(request) DO UPDATE
		SET closed_at=COALESCE(connector_forms.closed_at,excluded.closed_at),sealed=NULL,browser_ticket=NULL,
		    oauth_login=NULL,oauth_state_hash=NULL
		WHERE connector_forms.owner=excluded.owner AND connector_forms.space=excluded.space
		  AND connector_forms.recipe=excluded.recipe AND connector_forms.repository=excluded.repository
		  AND connector_forms.fields=excluded.fields`,
		binding.Request, binding.Owner, binding.Space, binding.Recipe, binding.Scope, s.deps.Now().Unix(), binding.Fields)
	if err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("forget connector credential: %w", err)
	}
	count, err := res.RowsAffected()
	if err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("forget connector receipt: %w", err)
	}
	if count != 1 {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return cv1.ConnectorFormState{State: "rejected"}, nil
}

func (s connectorFormOps) auditConnectorLease(ctx context.Context, ref, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("connector lease audit: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback is harmless after commit
	if err := audit(ctx, tx, auditEvent{actor: actorOf(ctx), event: "acquire", ref: ref, detail: id}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit connector lease audit: %w", err)
	}
	return nil
}
