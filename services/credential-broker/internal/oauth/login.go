// Package oauth prepares and exchanges a public-client OAuth login on the secret side.
package oauth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"golang.org/x/oauth2"
)

var ErrBinding = errors.New("OAuth response does not match the approved login")

type Start struct {
	Binding   cv1.ConnectorBinding
	Profile   ev1.RemoteOAuth
	Callback  string
	ExpiresAt time.Time
	Revision  int64
}

// Login contains secret state and must be sealed before a browser handoff.
type Login struct {
	Start
	ClientID, State, Verifier string
	Nonce                     string `json:",omitempty"`
}

type Return struct {
	State, Code, Issuer string
	Method, Failure     string
}

func Begin(ctx context.Context, provider ev1.Client, req Start, now time.Time) (Login, string, error) {
	if !req.valid(now) {
		return Login{}, "", ErrBinding
	}
	registration, err := provider.OAuthProvider(ctx, ev1.OAuthProviderReq{
		Profile: req.Profile, Action: "register", Callback: req.Callback,
	}, fmt.Sprintf("%s-oauth-register-%d", req.Binding.Request, req.Revision))
	if err != nil {
		return Login{}, "", fmt.Errorf("register OAuth public client: %w", err)
	}
	if !ev1.ValidOAuthValue(registration.ClientID) {
		return Login{}, "", ErrBinding
	}
	login := Login{Start: req, ClientID: registration.ClientID, State: oauth2.GenerateVerifier(), Verifier: oauth2.GenerateVerifier()}
	if req.Profile.JWKS != "" {
		login.Nonce = oauth2.GenerateVerifier()
	}
	return login, login.AuthorizationURL(), nil
}

func (l Login) AuthorizationURL() string {
	config := oauth2.Config{ClientID: l.ClientID, RedirectURL: l.Callback, Scopes: l.Profile.Scopes,
		Endpoint: oauth2.Endpoint{AuthURL: l.Profile.Authorization}}
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(l.Verifier), oauth2.SetAuthURLParam("resource", l.Profile.Resource)}
	if l.Profile.ResponseMode == "form_post" {
		options = append(options, oauth2.SetAuthURLParam("response_mode", "form_post"))
	}
	if l.Nonce != "" {
		options = append(options, oauth2.SetAuthURLParam("nonce", l.Nonce))
	}
	return config.AuthCodeURL(l.State, options...)
}

func (r Start) valid(now time.Time) bool {
	return r.Binding.Valid() && r.Binding.Scope == r.Profile.Scope() && ev1.ValidOAuthCallback(r.Callback) &&
		r.ExpiresAt.After(now) && !r.ExpiresAt.After(now.Add(10*time.Minute)) &&
		(r.Profile.ResponseMode == "" || r.Profile.ResponseMode == "query" || r.Profile.ResponseMode == "form_post")
}

// Exchange requires the caller to claim the sealed login once before spending the authorization code.
func (l Login) Exchange(ctx context.Context, provider ev1.Client, callback Return, now time.Time) (*ev1.OAuthToken, error) {
	if !l.Matches(callback, now) {
		return nil, ErrBinding
	}
	res, err := provider.OAuthProvider(ctx, ev1.OAuthProviderReq{Profile: l.Profile, Action: "exchange",
		ClientID: l.ClientID, Callback: l.Callback, Code: callback.Code, Verifier: l.Verifier, Nonce: l.Nonce}, fmt.Sprintf("%s-oauth-exchange-%d", l.Binding.Request, l.Revision))
	if err != nil {
		return nil, fmt.Errorf("exchange approved OAuth code: %w", err)
	}
	if res.Token == nil {
		return nil, ErrBinding
	}
	return res.Token, nil
}

func (l Login) Matches(r Return, now time.Time) bool {
	return l.valid(now) && l.State != "" && subtle.ConstantTimeCompare([]byte(r.State), []byte(l.State)) == 1 &&
		l.acceptsReturn(r)
}

func (l Login) acceptsReturn(r Return) bool {
	if l.Profile.ResponseMode == "form_post" {
		if r.Method != "POST" {
			return false
		}
	} else if !slices.Contains([]string{"", "GET"}, r.Method) {
		return false
	}
	return r.validOutcome() && (r.Issuer == l.Profile.Issuer || r.Issuer == "" && !l.Profile.IssuerInCallback)
}

func (r Return) validOutcome() bool {
	if r.Failure == "" {
		return ev1.ValidOAuthValue(r.Code)
	}
	return r.Code == "" && slices.Contains([]string{"access_denied", "temporarily_unavailable", "server_error"}, r.Failure)
}
