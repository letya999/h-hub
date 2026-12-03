package v1

import (
	"context"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

const OAuthProviderOp = "OAuthProvider"
const OAuthCallbackRoute = cv1.ConnectorOAuthCallback

type OAuthProviderReq = cv1.ProviderRequest

type OAuthProviderResp struct {
	ClientID string
	Token    *OAuthToken
	Device   *DeviceGrant `json:",omitempty"`
	Outcome  string       `json:",omitempty"`
}

type DeviceGrant = cv1.DeviceGrant
type OAuthToken = cv1.OAuthToken

func ValidOAuthCallback(raw string) bool { return cv1.ValidOAuthCallback(raw) }

// ValidOAuthValue permits opaque provider identifiers and tokens without whitespace or controls.
func ValidOAuthValue(v string) bool { return cv1.ValidOAuthValue(v) }

func (c Client) OAuthProvider(ctx context.Context, r OAuthProviderReq, key string) (OAuthProviderResp, error) {
	var out OAuthProviderResp
	err := c.call(ctx, "OAuthProvider", r, &out, key)
	return out, err
}
