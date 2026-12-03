package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/services/credential-broker/internal/oauth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

type connectorOAuthOps struct{ connectorFormOps }

func (s connectorOAuthOps) startConnectorOAuth(ctx context.Context, req cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
	var out cv1.StartConnectorOAuthResp
	f, err := s.claimOAuthStart(ctx, req)
	if err != nil {
		return out, err
	}
	if len(f.oauthLogin) != 0 {
		login, err := s.openOAuthLogin(f)
		if err != nil {
			return out, err
		}
		return cv1.StartConnectorOAuthResp{AuthorizationURL: login.AuthorizationURL()}, nil
	}
	login, link, err := s.registerOAuthLogin(ctx, f)
	if err != nil {
		return out, errors.Join(err, s.failOAuth(ctx, f))
	}
	if err := s.saveOAuthLogin(ctx, f, login); err != nil {
		return out, err
	}
	return cv1.StartConnectorOAuthResp{AuthorizationURL: link}, nil
}

func (s connectorOAuthOps) claimOAuthStart(ctx context.Context, req cv1.StartConnectorOAuthReq) (connectorForm, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (connectorForm, error) { //nolint:wrapcheck // form refusal is typed
		f, err := readConnectorForm(ctx, tx, req.Request)
		if herrors.CodeOf(err) == herrors.CodeNotFound {
			return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if err != nil {
			return f, err
		}
		now := s.deps.Now()
		proof := cv1.SubmitConnectorFormReq{Request: req.Request, InitData: req.InitData, BrowserTicket: req.BrowserTicket}
		if !f.acceptsOAuth(now) || !s.verifyFormProof(proof, f, now, telegramPublicKey()) {
			return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if len(f.oauthLogin) != 0 {
			return f, nil
		}
		return f, claimOAuthEffect(ctx, tx, oauthRequest(f, "register", actorOf(ctx), now), nil)
	})
}

func (s connectorOAuthOps) registerOAuthLogin(ctx context.Context, f connectorForm) (oauth.Login, string, error) {
	var config oauthForm
	if err := json.Unmarshal(f.oauthProfile, &config); err != nil {
		return oauth.Login{}, "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	client, err := s.oauthProvider(ctx)
	if err != nil {
		return oauth.Login{}, "", err
	}
	start := oauth.Start{Binding: f.binding, Profile: config.Profile, Callback: config.Callback, ExpiresAt: time.Unix(f.expires, 0)}
	return oauth.Begin(ctx, client, start, s.deps.Now()) //nolint:wrapcheck // keep the provider refusal code
}

func (s connectorOAuthOps) completeConnectorOAuth(ctx context.Context, req cv1.CompleteConnectorOAuthReq) (cv1.ConnectorFormState, error) {
	var out cv1.ConnectorFormState
	if !ev1.ValidOAuthValue(req.State) || len(req.State) != 43 {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	callback := oauth.Return{State: req.State, Code: req.Code, Issuer: req.Issuer}
	claim, err := s.claimOAuthCallback(ctx, callback)
	if err != nil {
		return out, err
	}
	credential, err := s.exchangeOAuthCallback(ctx, claim.login, callback)
	if err != nil {
		return out, errors.Join(err, s.failOAuth(ctx, claim.form))
	}
	if err := s.saveOAuthCredential(ctx, claim.form, credential); err != nil {
		return out, err
	}
	return cv1.ConnectorFormState{State: "pending"}, nil
}

type oauthClaim struct {
	form  connectorForm
	login oauth.Login
}

func (s connectorOAuthOps) claimOAuthCallback(ctx context.Context, callback oauth.Return) (oauthClaim, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (oauthClaim, error) { //nolint:wrapcheck // callback refusal is typed
		var claim oauthClaim
		var request string
		err := tx.QueryRowContext(ctx, `SELECT request FROM connector_forms WHERE oauth_state_hash=?1`, oauthStateHash(callback.State)).Scan(&request)
		if errors.Is(err, sql.ErrNoRows) {
			return claim, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if err != nil {
			return claim, fmt.Errorf("look up OAuth callback: %w", err)
		}
		claim.form, err = readConnectorForm(ctx, tx, request)
		if err != nil {
			return claim, err
		}
		now := s.deps.Now()
		claim.login, err = s.openOAuthLogin(claim.form)
		if err != nil || !claim.form.acceptsOAuth(now) || !claim.login.Matches(callback, now) {
			return claim, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return claim, claimOAuthEffect(ctx, tx, oauthRequest(claim.form, "callback", actorOf(ctx), now),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET oauth_login=NULL, oauth_state_hash=NULL
					WHERE request=?1 AND oauth_state_hash=?2`, request, oauthStateHash(callback.State))
				return connectorFormWrite(res, err)
			})
	})
}

func (f connectorForm) acceptsOAuth(now time.Time) bool {
	return len(f.oauthProfile) != 0 && f.state == "open" && f.expires > now.Unix()
}

func (s connectorOAuthOps) exchangeOAuthCallback(ctx context.Context, login oauth.Login, callback oauth.Return) (oauthCredential, error) {
	client, err := s.oauthProvider(ctx)
	if err != nil {
		return oauthCredential{}, err
	}
	token, err := login.Exchange(ctx, client, callback, s.deps.Now())
	if err != nil {
		return oauthCredential{}, fmt.Errorf("fetch connector OAuth credential: %w", err)
	}
	return oauthCredential{ClientID: login.ClientID, Token: *token, ExpiresAt: s.deps.Now().Unix() + token.ExpiresIn}, nil
}

func (s connectorOAuthOps) oauthProvider(ctx context.Context) (ev1.Client, error) {
	if s.deps.OAuthClient == nil {
		return ev1.Client{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return s.deps.OAuthClient(ctx)
}
