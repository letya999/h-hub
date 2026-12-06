package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/services/credential-broker/internal/oauth"
	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/seal"
	"github.com/letya999/h-hub/shared/store"
)

const oauthSealPurpose = "connector-oauth-login"

type oauthForm struct {
	Profile  cv1.OAuthProfile
	Callback string
}

type oauthCredential struct {
	ClientID  string
	Token     ev1.OAuthToken
	ExpiresAt int64
}

func encodeOAuthForm(r cv1.OpenConnectorFormReq) ([]byte, error) {
	if r.OAuth == nil && r.Callback == "" {
		return nil, nil
	}
	if r.OAuth == nil || r.Binding.Scope != r.OAuth.Scope() || r.Binding.Fields != "" || !ev1.ValidOAuthCallback(r.Callback) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return json.Marshal(oauthForm{Profile: *r.OAuth, Callback: r.Callback}) //nolint:wrapcheck // bounded known fields
}

func (s connectorFormOps) recordConnectorForm(ctx context.Context, r cv1.OpenConnectorFormReq, profile []byte) error {
	plan, err := encodeBindingPlan(r.Plan)
	if err != nil {
		return err
	}
	record, err := newFormRecord(s.deps.Sealer, r)
	if err != nil {
		return err
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retain form and machine errors
		b := r.Binding
		res, err := tx.ExecContext(ctx, `INSERT INTO connector_forms
			(request,owner,space,recipe,credential_scope,principal,expires_at,fields,oauth_profile,binding_plan,
			 form_definition,form_loopback)
		VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12) ON CONFLICT(request) DO NOTHING`,
			b.Request, b.Owner, b.Space, b.Recipe, b.Scope, r.Principal, r.ExpiresAt, b.Fields, profile, plan,
			record.definition, r.Loopback)
		if err != nil {
			return fmt.Errorf("open credential form: %w", err)
		}
		created, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("count opened credential forms: %w", err)
		}
		if created == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO connector_intake(request,expires_at,browser_ticket,form_key)
			VALUES(?1,?2,?3,?4)`, b.Request, r.ExpiresAt, record.ticket, record.key); err != nil {
			return fmt.Errorf("open transient credential intake: %w", err)
		}
		initial := "unpaired"
		if r.Loopback {
			initial = "open"
		}
		if err := connectorFormMachine.Create(ctx, tx, clock.System(), fsm.CreateReq{ID: b.Request, Initial: initial,
			Actor: actorOf(ctx), Deadline: time.Unix(r.ExpiresAt, 0)}); err != nil {
			return fmt.Errorf("record opened credential intake: %w", err)
		}
		return nil
	})
}

func oauthStateHash(state string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(state))) }

func decodeSealedRecord[T any](sealer *seal.Seal, purpose, id string, blob []byte, out *T) error {
	raw, err := sealer.Open(purpose, id, blob)
	if err != nil {
		return fmt.Errorf("open credential record: %w", err)
	}
	defer clear(raw)
	if json.Unmarshal(raw, out) != nil {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return nil
}

func (s connectorOAuthOps) openOAuthLogin(f connectorForm) (oauth.Login, error) {
	var login oauth.Login
	err := decodeSealedRecord(s.deps.Sealer, oauthSealPurpose, f.attempt.id, f.oauthLogin, &login)
	if herrors.CodeOf(err) == herrors.CodeInvalid || err == nil && login.Binding != f.binding {
		return oauth.Login{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return login, err
}

func (s connectorOAuthOps) saveOAuthLogin(ctx context.Context, f connectorForm, login oauth.Login) error {
	blob, err := s.sealOAuth(oauthSealPurpose, f.attempt.id, login)
	if err != nil {
		return err
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retain form and machine errors
		now := s.deps.Now()
		return f.attempt.transition(ctx, tx, intakeRequest(f, "registered", "broker", now), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			res, err := tx.ExecContext(ctx, `UPDATE connector_code_attempts SET login=?2, state_hash=?3
				WHERE id=?1 AND EXISTS (SELECT 1 FROM connector_intake i
					WHERE i.request=connector_code_attempts.request AND i.expires_at>?4)`,
				f.attempt.id, blob, oauthStateHash(login.State), now.Unix())
			return connectorFormWrite(res, err)
		})
	})
}

func (s connectorOAuthOps) saveOAuthCredential(ctx context.Context, f connectorForm, credential oauthCredential) error {
	blob, err := s.sealOAuth(connectorSealPurpose, f.binding.Request, credential)
	if err != nil {
		return err
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retain form and machine errors
		now := s.deps.Now()
		return f.attempt.transition(ctx, tx, intakeRequest(f, "finish", "broker", now), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			if err := clearProviderAttempt(ctx, tx, f.attempt); err != nil {
				return err
			}
			return submitConnectorFormTx(ctx, tx, f, blob, now)
		})
	})
}

func (s connectorOAuthOps) sealOAuth(purpose, request string, value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode OAuth record: %w", err)
	}
	blob, err := s.deps.Sealer.Seal(purpose, request, raw)
	if err != nil {
		return nil, fmt.Errorf("seal OAuth record: %w", err)
	}
	return blob, nil
}

func connectorFormWrite(res sql.Result, err error) error {
	if err != nil {
		return fmt.Errorf("write credential intake: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count credential intake rows: %w", err)
	}
	if n != 1 {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return nil
}

func connectorLeaseFields(f connectorForm, plain []byte) (map[string]string, error) {
	if f.binding.Fields == "" {
		return map[string]string{"value": string(plain)}, nil
	}
	var fields map[string]string
	if err := json.Unmarshal(plain, &fields); err != nil {
		return nil, fmt.Errorf("read connector credential fields: %w", err)
	}
	return fields, nil
}
