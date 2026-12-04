package svc

import (
	"cmp"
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
	switch req.Mode {
	case "device":
		return (connectorDeviceOps{s}).startDeviceAuthorization(ctx, req)
	case "", "authorization-code":
	default:
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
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
		proof := cv1.SubmitConnectorFormReq{Request: req.Request, BrowserTicket: req.BrowserTicket,
			BrowserSession: req.BrowserSession, Loopback: req.Loopback}
		if !f.acceptsOAuth(now) || !s.verifyFormProof(proof, f) {
			return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if req.Revision != f.revision {
			return f, herrors.ErrStale
		}
		f.attempt, err = beginIntakeAttempt(ctx, tx, f, cmp.Or(req.Mode, "authorization-code"))
		if err != nil {
			return f, err
		}
		if len(f.oauthLogin) != 0 || len(f.deviceLogin) != 0 {
			return f, nil
		}
		return f, claimOAuthEffect(ctx, tx, intakeProtocols[f.attempt.method].machine, intakeRequest(f, "register", actorOf(ctx), now), nil)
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
	start := oauth.Start{Binding: f.binding, Profile: config.Profile, Callback: config.Callback, ExpiresAt: time.Unix(f.expires, 0), Revision: f.revision}
	return oauth.Begin(ctx, client, start, s.deps.Now()) //nolint:wrapcheck // keep the provider refusal code
}

func (s connectorOAuthOps) completeConnectorOAuth(ctx context.Context, req cv1.CompleteConnectorOAuthReq) (cv1.ConnectorFormState, error) {
	var out cv1.ConnectorFormState
	if !ev1.ValidOAuthValue(req.State) || len(req.State) != 43 {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	callback := oauth.Return{State: req.State, Code: req.Code, Issuer: req.Issuer, Method: req.Method, Failure: req.Failure}
	claim, err := s.claimOAuthCallback(ctx, callback)
	if err != nil {
		return out, err
	}
	out.Request = claim.form.binding.Request
	if claim.recorded != "" {
		out.State = claim.recorded
		return out, nil
	}
	if callback.Failure != "" {
		out.State = "rejected"
		return out, s.failOAuth(ctx, claim.form)
	}
	credential, err := s.exchangeOAuthCallback(ctx, claim.login, callback)
	if err != nil {
		if herrors.CodeOf(err) != herrors.CodeForbidden {
			out.State = cv1.FormAwaitingDecision
			return out, s.markOAuthUncertain(ctx, claim.form)
		}
		return out, errors.Join(err, s.failOAuth(ctx, claim.form))
	}
	if err := s.saveOAuthCredential(ctx, claim.form, credential); err != nil {
		return out, err
	}
	out.State = "pending"
	return out, nil
}

type oauthClaim struct {
	form     connectorForm
	login    oauth.Login
	recorded string
}

func (s connectorOAuthOps) claimOAuthCallback(ctx context.Context, callback oauth.Return) (oauthClaim, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (oauthClaim, error) { //nolint:wrapcheck // callback refusal is typed
		var claim oauthClaim
		var request string
		var proof sql.NullString
		hash := oauthStateHash(callback.State)
		err := tx.QueryRowContext(ctx, `SELECT f.request,CASE WHEN f.oauth_return_hash=?1 THEN f.oauth_return_proof END FROM connector_forms f
			LEFT JOIN connector_code_attempts a ON a.request=f.request
			WHERE a.state_hash=?1 OR f.oauth_return_hash=?1`, hash).Scan(&request, &proof)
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
		fingerprint := oauthStateHash(callback.State + "\x00" + callback.Code + "\x00" + callback.Issuer + "\x00" + callback.Method + "\x00" + callback.Failure)
		if proof.Valid {
			if fingerprint != proof.String {
				return claim, herrors.New(herrors.CodeForbidden, "err.forbidden")
			}
			claim.recorded, err = oauthReturnStatus(ctx, tx, claim.form)
			return claim, err
		}
		now := s.deps.Now()
		claim.login, err = s.openOAuthLogin(claim.form)
		if err != nil || !claim.form.acceptsOAuth(now) || !claim.login.Matches(callback, now) {
			return claim, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return claim, claimOAuthEffect(ctx, tx, intakeProtocols["authorization-code"].machine, intakeRequest(claim.form, "callback", actorOf(ctx), now),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				return claim.form.recordOAuthReturn(ctx, tx, hash, fingerprint)
			})
	})
}

func (f connectorForm) recordOAuthReturn(ctx context.Context, tx *sql.Tx, hash, fingerprint string) error {
	if err := clearProviderAttempt(ctx, tx, f.attempt); err != nil {
		return err
	}
	return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET oauth_return_hash=?2,oauth_return_proof=?3 WHERE request=?1`,
		f.binding.Request, hash, fingerprint))
}

func oauthReturnStatus(ctx context.Context, tx connectorFormReader, form connectorForm) (string, error) {
	if form.state != "open" {
		return form.state, nil
	}
	if form.attempt.id == "" {
		return "paired", nil
	}
	var state string
	if err := tx.QueryRowContext(ctx, "SELECT state FROM fsm_machines WHERE kind=?1 AND id=?2",
		intakeProtocols[form.attempt.method].machine.Kind(), form.attempt.id).Scan(&state); err != nil {
		return "", fmt.Errorf("read OAuth callback outcome: %w", err)
	}
	return state, nil
}

func (s connectorOAuthOps) markOAuthUncertain(ctx context.Context, f connectorForm) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve the persisted OAuth transition
		return markOAuthUncertainTx(ctx, tx, f, s.deps.Now())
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
