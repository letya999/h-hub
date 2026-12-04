package svc

import (
	"context"
	"crypto/rand"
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

type oauthAccess struct{ value, version string }

func (s connectorOAuthOps) oauthLeaseToken(ctx context.Context, f connectorForm, verify bool) (oauthAccess, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	for {
		credential, err := s.openOAuthCredential(f)
		if err != nil {
			return oauthAccess{}, err
		}
		if credential.ExpiresAt > s.deps.Now().Unix() {
			return oauthAccess{value: credential.Token.AccessToken, version: f.version.id}, nil
		}
		if verify || !ev1.ValidOAuthValue(credential.Token.RefreshToken) {
			return oauthAccess{}, oauthSignInAgain()
		}
		value, err := s.refreshOAuth(ctx, f, credential)
		if !errors.Is(err, herrors.ErrStale) {
			return value, err
		}
		f, err = s.awaitOAuthRefresh(ctx, f.binding)
		if err != nil {
			return oauthAccess{}, err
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
	plain, err := s.deps.Sealer.Open(connectorSealPurpose, f.version.sealContext, f.version.material)
	if err != nil {
		return credential, fmt.Errorf("open OAuth credential: %w", err)
	}
	if err := json.Unmarshal(plain, &credential); err != nil || !ev1.ValidOAuthValue(credential.Token.AccessToken) {
		return credential, oauthSignInAgain()
	}
	return credential, nil
}

func (s connectorOAuthOps) refreshOAuth(ctx context.Context, f connectorForm, old oauthCredential) (oauthAccess, error) {
	var config oauthForm
	if err := json.Unmarshal(f.oauthProfile, &config); err != nil || config.Profile.Scope() != f.binding.Scope {
		return oauthAccess{}, oauthSignInAgain()
	}
	client, err := s.oauthProvider(ctx)
	if err != nil {
		return oauthAccess{}, err
	}
	if err := s.claimOAuthRefresh(ctx, f); err != nil {
		if errors.Is(err, fsm.ErrBadTransition) {
			return oauthAccess{}, herrors.ErrStale
		}
		return oauthAccess{}, err
	}

	// Settle the claimed rotation even when the triggering call disconnects.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	callCtx, stop := context.WithTimeout(work, 6*time.Second)
	reply, err := client.OAuthProvider(callCtx, ev1.OAuthProviderReq{Profile: config.Profile, Action: "refresh",
		ClientID: old.ClientID, RefreshToken: old.Token.RefreshToken},
		f.binding.Request+"-oauth-refresh-"+f.version.id)
	stop()
	next, accept := old.renewed(reply.Token, s.deps.Now())
	if err != nil || !accept {
		// A provider may already have rotated the old grant when its response is lost.
		return oauthAccess{}, errors.Join(oauthSignInAgain(), s.failOAuth(work, f))
	}
	version, err := s.storeOAuthRefresh(work, f, next)
	if err != nil {
		return oauthAccess{}, err
	}
	return oauthAccess{value: next.Token.AccessToken, version: version}, nil
}

func (c oauthCredential) renewed(token *ev1.OAuthToken, now time.Time) (oauthCredential, bool) {
	if token == nil || !ev1.ValidOAuthValue(token.AccessToken) || token.ExpiresIn <= 0 {
		return c, false
	}
	next := *token
	if next.Subject != "" && next.Subject != c.Token.Subject {
		return c, false
	}
	next.Subject = c.Token.Subject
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
		return claimOAuthEffect(ctx, tx, oauthMachine, oauthRequest(f, "refresh", "broker", s.deps.Now()),
			func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
				return checkOAuthRefreshBinding(ctx, tx, f)
			})
	})
}

func (s connectorOAuthOps) storeOAuthRefresh(ctx context.Context, f connectorForm, next oauthCredential) (string, error) {
	id := "version-" + rand.Text()
	blob, err := s.sealOAuth(connectorSealPurpose, id, next)
	if err != nil {
		return "", err
	}
	err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		now := s.deps.Now()
		req := oauthRequest(f, "refresh-store", "broker", now)
		return oauthMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			if err := checkOAuthRefreshBinding(ctx, tx, f); err != nil {
				return err
			}
			v := connectorVersion{id: id, account: f.version.account, sealContext: id, material: blob}
			return replaceConnectorVersion(ctx, tx, f.version.id, v, now)
		})
	})
	if err != nil {
		return "", fmt.Errorf("publish refreshed credential: %w", err)
	}
	return id, nil
}

func checkOAuthRefreshBinding(ctx context.Context, tx *sql.Tx, f connectorForm) error {
	current, err := readBoundConnectorForm(ctx, tx, f.binding)
	if err != nil {
		return err
	}
	if current.state != "ready" || current.version.id != f.version.id || f.version.id == "" {
		return herrors.ErrStale
	}
	return nil
}
