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
			(request,owner,space,recipe,repository,telegram_user,telegram_bot,expires_at,browser_ticket,fields,oauth_profile,binding_plan,
			 form_definition,form_key,form_loopback)
		VALUES(?1,?2,?3,?4,?5,?6,0,?7,?8,?9,?10,?11,?12,?13,?14) ON CONFLICT(request) DO NOTHING`,
			b.Request, b.Owner, b.Space, b.Recipe, b.Scope, r.UserID, r.ExpiresAt, record.ticket, b.Fields, profile, plan,
			record.definition, record.key, r.Loopback)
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
		initial := "unpaired"
		if r.Loopback {
			initial = "open"
		}
		if err := connectorFormMachine.Create(ctx, tx, clock.System(), fsm.CreateReq{ID: b.Request, Initial: initial,
			Actor: actorOf(ctx), Deadline: time.Unix(r.ExpiresAt, 0)}); err != nil {
			return fmt.Errorf("record opened credential intake: %w", err)
		}
		if len(profile) == 0 {
			return nil
		}
		return oauthMachine.Create(ctx, tx, clock.System(), fsm.CreateReq{ID: b.Request, Initial: "paired",
			Actor: actorOf(ctx), Deadline: time.Unix(r.ExpiresAt, 0)})
	})
}

func oauthStateHash(state string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(state))) }

func (s connectorOAuthOps) openOAuthLogin(f connectorForm) (oauth.Login, error) {
	var login oauth.Login
	raw, err := s.deps.Sealer.Open(oauthSealPurpose, f.binding.Request, f.oauthLogin)
	if err != nil {
		return login, fmt.Errorf("open OAuth login: %w", err)
	}
	if err := json.Unmarshal(raw, &login); err != nil || login.Binding != f.binding {
		return login, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return login, nil
}

func (s connectorOAuthOps) saveOAuthLogin(ctx context.Context, f connectorForm, login oauth.Login) error {
	blob, err := s.sealOAuth(oauthSealPurpose, f.binding.Request, login)
	if err != nil {
		return err
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retain form and machine errors
		now := s.deps.Now()
		return oauthMachine.Transition(ctx, tx, oauthRequest(f, "registered", "broker", now), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET oauth_login=?2, oauth_state_hash=?3
				WHERE request=?1 AND expires_at>?4 AND EXISTS (
					SELECT 1 FROM fsm_machines WHERE kind='connector-form' AND id=?1 AND state='open')`,
				f.binding.Request, blob, oauthStateHash(login.State), now.Unix())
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
		event := "store"
		if len(f.deviceLogin) != 0 {
			event = "store-device"
		}
		return oauthMachine.Transition(ctx, tx, oauthRequest(f, event, "broker", now), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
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
