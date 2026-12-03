package svc

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

func oauthSignInAgain() error {
	return herrors.New(herrors.CodeForbidden, "err.connector-sign-in-again")
}

func (s connectorOAuthOps) oauthLeaseToken(ctx context.Context, f connectorForm, verify bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	for {
		credential, err := s.openOAuthCredential(f)
		if err != nil {
			return "", err
		}
		if credential.ExpiresAt > s.deps.Now().Unix() {
			return credential.Token.AccessToken, nil
		}
		if verify || !ev1.ValidOAuthValue(credential.Token.RefreshToken) {
			return "", oauthSignInAgain()
		}
		value, err := s.refreshOAuth(ctx, f, credential)
		if !errors.Is(err, herrors.ErrStale) {
			return value, err
		}
		f, err = s.awaitOAuthRefresh(ctx, f.binding)
		if err != nil {
			return "", err
		}
	}
}

func (s connectorOAuthOps) awaitOAuthRefresh(ctx context.Context, binding cv1.ConnectorBinding) (connectorForm, error) {
	timer := time.NewTimer(50 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return connectorForm{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	f, err := s.boundConnectorForm(ctx, binding)
	if err == nil && f.state != "ready" {
		err = oauthSignInAgain()
	}
	return f, err
}

func (s connectorOAuthOps) openOAuthCredential(f connectorForm) (oauthCredential, error) {
	var credential oauthCredential
	plain, err := s.deps.Sealer.Open(connectorSealPurpose, f.binding.Request, f.sealed)
	if err != nil {
		return credential, fmt.Errorf("open OAuth credential: %w", err)
	}
	if err := json.Unmarshal(plain, &credential); err != nil || !ev1.ValidOAuthValue(credential.Token.AccessToken) {
		return credential, oauthSignInAgain()
	}
	return credential, nil
}

func (s connectorOAuthOps) refreshOAuth(ctx context.Context, f connectorForm, old oauthCredential) (string, error) {
	var config oauthForm
	if err := json.Unmarshal(f.oauthProfile, &config); err != nil || config.Profile.Scope() != f.binding.Scope {
		return "", oauthSignInAgain()
	}
	client, err := s.oauthProvider(ctx)
	if err != nil {
		return "", err
	}
	if err := s.claimOAuthRefresh(ctx, f); err != nil {
		if errors.Is(err, fsm.ErrBadTransition) {
			return "", herrors.ErrStale
		}
		return "", err
	}

	// Settle the claimed rotation even when the triggering call disconnects.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	callCtx, stop := context.WithTimeout(work, 6*time.Second)
	reply, err := client.OAuthProvider(callCtx, ev1.OAuthProviderReq{Profile: config.Profile, Action: "refresh",
		ClientID: old.ClientID, RefreshToken: old.Token.RefreshToken},
		fmt.Sprintf("%s-oauth-refresh-%x", f.binding.Request, sha256.Sum256(f.sealed)))
	stop()
	next, accept := old.renewed(reply.Token, s.deps.Now())
	if err != nil || !accept {
		// A provider may already have rotated the old grant when its response is lost.
		return "", errors.Join(oauthSignInAgain(), s.failOAuth(work, f))
	}
	if err := s.storeOAuthRefresh(work, f, next); err != nil {
		return "", err
	}
	return next.Token.AccessToken, nil
}

func (c oauthCredential) renewed(token *ev1.OAuthToken, now time.Time) (oauthCredential, bool) {
	if token == nil || !ev1.ValidOAuthValue(token.AccessToken) || token.ExpiresIn <= 0 {
		return c, false
	}
	next := *token
	if next.RefreshToken == "" {
		next.RefreshToken = c.Token.RefreshToken
	}
	if next.Scope == "" {
		next.Scope = c.Token.Scope
	}
	previous := strings.Fields(c.Token.Scope)
	if len(previous) > 0 && slices.ContainsFunc(strings.Fields(next.Scope), func(scope string) bool { return !slices.Contains(previous, scope) }) {
		return c, false
	}
	return oauthCredential{ClientID: c.ClientID, Token: next, ExpiresAt: now.Unix() + next.ExpiresIn}, true
}

func (s connectorOAuthOps) claimOAuthRefresh(ctx context.Context, f connectorForm) error {
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retain the stale refresh signal
		return claimOAuthEffect(ctx, tx, oauthRequest(f, "refresh", "broker", s.deps.Now()),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				var request string
				err := tx.QueryRowContext(ctx, `SELECT f.request FROM connector_forms f
					JOIN fsm_machines m ON m.kind='connector-form' AND m.id=f.request
					WHERE f.request=?1 AND f.sealed=?2 AND m.state='ready'`, f.binding.Request, f.sealed).Scan(&request)
				if errors.Is(err, sql.ErrNoRows) {
					return herrors.ErrStale
				}
				if err != nil {
					return fmt.Errorf("check OAuth refresh binding: %w", err)
				}
				return nil
			})
	})
}

func (s connectorOAuthOps) storeOAuthRefresh(ctx context.Context, f connectorForm, next oauthCredential) error {
	blob, err := s.sealOAuth(connectorSealPurpose, f.binding.Request, next)
	if err != nil {
		return err
	}
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // retain the closed binding refusal
		req := oauthRequest(f, "refresh-store", "broker", s.deps.Now())
		return oauthMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			res, err := tx.ExecContext(ctx, `UPDATE connector_forms SET sealed=?3 WHERE request=?1
				AND sealed=?2 AND EXISTS (SELECT 1 FROM fsm_machines WHERE kind='connector-form' AND id=?1 AND state='ready')`,
				f.binding.Request, f.sealed, blob)
			return connectorFormWrite(res, err)
		})
	})
}
