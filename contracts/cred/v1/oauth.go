package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/letya999/h-hub/shared/httpapi"
)

const ConnectorOAuthCallback = "/connector-oauth/callback"

// OAuthProfile is reviewed public metadata. Scope binds it to a connector approval.
type OAuthProfile struct {
	Resource, Issuer, Authorization, Token, Registration string
	Scopes                                               []string
	ClientMetadata, IssuerInCallback                     bool
	ResponseMode                                         string `json:",omitempty"`
	ClientID, RedirectURI, ClientSecretRef, JWKS         string `json:",omitempty"`
	DeviceAuthorization                                  string `json:",omitempty"`
	VerifyPath, VerifyPermission                         string `json:",omitempty"`
}

func (p OAuthProfile) Scope() string {
	raw, err := json.Marshal(p)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

type StartConnectorOAuthReq struct {
	Request, BrowserTicket string
	Loopback               bool
	BrowserSession         string `json:",omitempty"`
	Mode                   string `json:",omitempty"`
	Revision               int64  `json:",omitempty"`
}
type StartConnectorOAuthResp struct {
	AuthorizationURL string
	Device           *DevicePrompt `json:",omitempty"`
}

type DevicePrompt struct {
	UserCode, VerificationURI, VerificationURIComplete string
	VerificationHost                                   string
	ExpiresAt                                          int64
}
type CompleteConnectorOAuthReq struct {
	State, Code, Issuer string
	Method, Failure     string `json:",omitempty"`
}

func ConnectorOAuthOps(
	start func(context.Context, StartConnectorOAuthReq) (StartConnectorOAuthResp, error),
	complete func(context.Context, CompleteConnectorOAuthReq) (ConnectorFormState, error),
) map[string]httpapi.Handler {
	return map[string]httpapi.Handler{"StartConnectorOAuth": op(start), "CompleteConnectorOAuth": op(complete)}
}

func (c HTTP) StartConnectorOAuth(ctx context.Context, r StartConnectorOAuthReq) (StartConnectorOAuthResp, error) {
	var out StartConnectorOAuthResp
	if err := c.C.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: "/v1/StartConnectorOAuth", Req: r, Resp: &out,
		Key: r.Request + "-oauth-start-" + strconv.FormatInt(r.Revision, 10), Limit: httpapi.MaxBody}); err != nil {
		return out, fmt.Errorf("start connector OAuth: %w", err)
	}
	return out, nil
}

func (c HTTP) CompleteConnectorOAuth(ctx context.Context, r CompleteConnectorOAuthReq) (ConnectorFormState, error) {
	var out ConnectorFormState
	if err := c.C.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: "/v1/CompleteConnectorOAuth", Req: r, Resp: &out,
		Key: fmt.Sprintf("%x", sha256.Sum256([]byte(r.State))), Limit: httpapi.MaxBody}); err != nil {
		return out, fmt.Errorf("complete connector OAuth: %w", err)
	}
	return out, nil
}
