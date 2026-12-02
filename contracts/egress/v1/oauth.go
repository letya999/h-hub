package v1

import (
	"context"
	"net/url"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

const OAuthProviderOp = "OAuthProvider"
const OAuthCallbackRoute = cv1.ConnectorOAuthCallback

type OAuthProviderReq struct {
	Profile                                          RemoteOAuth
	Action                                           string
	ClientID, Callback, Code, Verifier, RefreshToken string
}

type OAuthProviderResp struct {
	ClientID string
	Token    *OAuthToken
}

type OAuthToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope,omitempty"`
}

func ValidOAuthCallback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || u.EscapedPath() != OAuthCallbackRoute || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	u.Path, u.RawPath = "", ""
	_, err = cv1.ParseFormOrigin(u.String())
	return err == nil
}

// ValidOAuthValue permits opaque provider identifiers and tokens without whitespace or controls.
func ValidOAuthValue(v string) bool {
	return v != "" && len(v) <= 8192 && !strings.ContainsFunc(v, func(r rune) bool { return r < '!' || r > '~' })
}

func (c Client) OAuthProvider(ctx context.Context, r OAuthProviderReq, key string) (OAuthProviderResp, error) {
	var out OAuthProviderResp
	err := c.call(ctx, "OAuthProvider", r, &out, key)
	return out, err
}
