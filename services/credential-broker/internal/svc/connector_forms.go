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
	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

const connectorSealPurpose = "connector-user-credential"

type connectorForm struct {
	binding                  cv1.ConnectorBinding
	plan                     cv1.ConnectorBindingPlan
	user, bot, expires       int64
	state                    string
	ticket                   []byte
	version                  connectorVersion
	oauthProfile, oauthLogin []byte
}

type connectorFormOps struct{ *Server }

func (s connectorFormOps) connectorForms() cv1.ConnectorFormHandlers {
	return cv1.ConnectorFormHandlers{Open: s.openConnectorForm, Accounts: s.connectorFormAccounts, Submit: s.submitConnectorForm,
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
	var plan string
	err := db.QueryRowContext(ctx, `SELECT f.owner,f.space,f.recipe,f.repository,f.fields,f.telegram_user,f.telegram_bot,f.expires_at,
		m.state,f.browser_ticket,f.oauth_profile,f.oauth_login,f.binding_plan,
		coalesce(v.id,''),coalesce(v.account,''),coalesce(v.seal_context,''),v.material,coalesce(a.active_version,'')
		FROM connector_forms f JOIN fsm_machines m ON m.kind='connector-form' AND m.id=f.request
		LEFT JOIN connector_bindings b ON b.request=f.request
		LEFT JOIN connector_accounts a ON a.id=b.account AND a.owner=f.owner AND a.space=f.space
		LEFT JOIN fsm_machines binding ON binding.kind='credential-binding' AND binding.id=b.request
		LEFT JOIN connector_versions v ON v.account=a.id AND v.id=
			CASE WHEN m.state='pending' AND binding.state='pending' THEN b.candidate_version
			     WHEN m.state='ready' AND binding.state='active' THEN a.active_version END
			AND EXISTS (SELECT 1 FROM fsm_machines version WHERE version.kind='credential-version' AND version.id=v.id
				AND (version.state='staged' AND m.state='pending' OR version.state='published' AND v.id=a.active_version))
		WHERE f.request=$1`,
		request).Scan(&f.binding.Owner, &f.binding.Space, &f.binding.Recipe,
		&f.binding.Scope, &f.binding.Fields, &f.user, &f.bot, &f.expires, &f.state, &f.ticket, &f.oauthProfile, &f.oauthLogin,
		&plan, &f.version.id, &f.version.account, &f.version.sealContext, &f.version.material, &f.version.active)
	if errors.Is(err, sql.ErrNoRows) {
		return f, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return f, fmt.Errorf("load credential form: %w", err)
	}
	if err := decodeBindingPlan(plan, &f.plan); err != nil {
		return f, err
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
		(r.Plan == (cv1.ConnectorBindingPlan{}) || r.Plan.Valid()) &&
		r.ExpiresAt > now.Unix() && r.ExpiresAt <= now.Add(10*time.Minute).Unix()
}

func (f connectorForm) matchesOpen(r cv1.OpenConnectorFormReq, profile []byte) bool {
	return f.binding == r.Binding && f.plan == r.Plan && f.user == r.UserID && f.bot == r.BotID && f.expires == r.ExpiresAt && bytes.Equal(f.oauthProfile, profile)
}

func (f connectorForm) status(now time.Time) cv1.ConnectorFormState {
	if (f.state == "open" || f.state == "pending") && f.expires <= now.Unix() {
		return cv1.ConnectorFormState{State: "expired"}
	}
	return cv1.ConnectorFormState{State: f.state}
}

func (s connectorFormOps) boundConnectorForm(ctx context.Context, b cv1.ConnectorBinding) (connectorForm, error) {
	return readBoundConnectorForm(ctx, s.db, b)
}

func readBoundConnectorForm(ctx context.Context, db connectorFormReader, b cv1.ConnectorBinding) (connectorForm, error) {
	f, err := readConnectorForm(ctx, db, b.Request)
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
	f, err := s.pairedConnectorForm(ctx, r, key)
	if err != nil {
		return out, err
	}
	if len(f.oauthProfile) != 0 {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if f.state != "open" {
		return f.status(s.deps.Now()), nil
	}
	if r.AccountRef != "" {
		return s.submitLinkedConnectorAccount(ctx, f, r)
	}
	data, err := encodeConnectorInput(f.binding, r)
	if err != nil {
		return out, err
	}
	blob, err := s.deps.Sealer.Seal(connectorSealPurpose, f.binding.Request, data)
	if err != nil {
		return out, fmt.Errorf("seal user credential: %w", err)
	}
	err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return submitConnectorFormTx(ctx, tx, f, blob, s.deps.Now())
	})
	if err != nil && herrors.CodeOf(err) != herrors.CodeConflict {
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
	out, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (cv1.ConnectorFormState, error) {
		f, err := readBoundConnectorForm(ctx, tx, r.Binding)
		if err != nil {
			return cv1.ConnectorFormState{}, err
		}
		return settleConnectorIntake(ctx, tx, f, r.Verified, s.deps.Now())
	})
	if err != nil {
		return out, fmt.Errorf("record credential verification: %w", err)
	}
	return out, nil
}

func settleConnectorIntake(ctx context.Context, tx *sql.Tx, f connectorForm, verified bool, now time.Time) (cv1.ConnectorFormState, error) {
	if f.state == "ready" && !verified {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if f.state == "open" && verified {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if !verified || (f.state != "ready" && f.expires <= now.Unix()) {
		return cv1.ConnectorFormState{State: "rejected"}, closeConnectorForm(ctx, tx, f, now)
	}
	if f.state != "pending" {
		return f.status(now), nil
	}
	req := fsm.Request{ID: f.binding.Request, Event: "verify", Actor: actorOf(ctx), At: now}
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return activateConnectorBinding(ctx, tx, f, now)
	}); err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("settle credential intake: %w", err)
	}
	return cv1.ConnectorFormState{State: "ready"}, nil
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
	ref := cv1.CredentialAccountPrefix + f.version.account
	id, exp := s.leases.issue(ref, actorOf(ctx), s.deps.Now())
	if err := s.auditConnectorLease(ctx, ref, id); err != nil {
		s.leases.take(id, actorOf(ctx), now)
		return cv1.AcquireResp{}, err
	}
	return cv1.AcquireResp{Lease: id, ExpiresAt: exp, Fields: fields}, nil
}

func (s connectorFormOps) readConnectorAccess(ctx context.Context, f connectorForm, verify bool) (map[string]string, error) {
	if f.version.id == "" || len(f.version.material) == 0 {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if len(f.oauthProfile) != 0 {
		value, err := (connectorOAuthOps{s}).oauthLeaseToken(ctx, f, verify)
		if err != nil {
			return nil, err
		}
		return map[string]string{"value": value}, nil
	}
	plain, err := s.deps.Sealer.Open(connectorSealPurpose, f.version.sealContext, f.version.material)
	if err != nil {
		return nil, fmt.Errorf("open user credential: %w", err)
	}
	return connectorLeaseFields(f, plain)
}

func (s connectorFormOps) forgetConnectorCredential(ctx context.Context, binding cv1.ConnectorBinding) (cv1.ConnectorFormState, error) {
	if !binding.Valid() {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		f, err := readConnectorForm(ctx, tx, binding.Request)
		if herrors.CodeOf(err) == herrors.CodeNotFound {
			return recordClosedConnectorIntake(ctx, tx, binding)
		}
		if err != nil {
			return err
		}
		if f.binding != binding {
			return herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return closeConnectorForm(ctx, tx, f, s.deps.Now())
	})
	if err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("forget connector credential: %w", err)
	}
	return cv1.ConnectorFormState{State: "rejected"}, nil
}

func recordClosedConnectorIntake(ctx context.Context, tx *sql.Tx, b cv1.ConnectorBinding) error {
	// A deletion can precede form delivery, so reserve the identifier as closed.
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_forms
		(request,owner,space,recipe,repository,telegram_user,telegram_bot,expires_at,fields)
		VALUES(?1,?2,?3,?4,?5,0,0,0,?6)`, b.Request, b.Owner, b.Space, b.Recipe, b.Scope, b.Fields); err != nil {
		return fmt.Errorf("write closed credential intake: %w", err)
	}
	if err := connectorFormMachine.Create(ctx, tx, clock.System(), fsm.CreateReq{
		ID: b.Request, Initial: "rejected", Actor: actorOf(ctx)}); err != nil {
		return fmt.Errorf("record closed credential intake: %w", err)
	}
	return nil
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
