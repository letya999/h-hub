package svc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func validRemoteAuthorization(r ev1.RemoteReq) bool {
	a := r.Authorization
	if a == nil || r.DiscoverOAuth || (a.Verify && r.Tool != "") {
		return false
	}
	if a.Access != nil {
		return a.Profile == nil && a.Access.RemoteEndpoint == r.URL && a.Access.Binds(a.Binding)
	}
	return oauthAuthorizesEndpoint(a.Profile, a.Binding, r.URL)
}

func oauthAuthorizesEndpoint(p *ev1.RemoteOAuth, b cv1.ConnectorBinding, endpoint string) bool {
	return p != nil && p.Resource == endpoint && approvedOAuthProfile(*p) &&
		b.Valid() && b.Fields == "" && b.Scope == p.Scope()
}

func (c Credentials) remoteAuthorized(ctx context.Context, r ev1.RemoteReq, client *http.Client) (ev1.RemoteResp, error) {
	var out ev1.RemoteResp
	if !validRemoteAuthorization(r) {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	a := r.Authorization
	lease := cv1.AcquireConnectorReq{Binding: a.Binding, Verify: a.Verify, Destination: r.URL, Operation: "mcp", Route: r.Tool}
	return withConnectorLease(ctx, c, lease, func(fields map[string]string) (ev1.RemoteResp, error) {
		return useAuthorizedRemote(ctx, r, client, fields)
	})
}

func useAuthorizedRemote(ctx context.Context, r ev1.RemoteReq, client *http.Client, fields map[string]string) (ev1.RemoteResp, error) {
	if profile := r.Authorization.Profile; r.Authorization.Verify && profile != nil && profile.VerifyPath != "" {
		return verifyRemoteOAuth(ctx, client, *profile, fields)
	}
	return useRemoteCredential(ctx, r, client, fields)
}

func verifyRemoteOAuth(ctx context.Context, client *http.Client, profile ev1.RemoteOAuth, fields map[string]string) (ev1.RemoteResp, error) {
	endpoint, err := url.Parse(profile.Resource)
	if err != nil {
		return ev1.RemoteResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	access := ev1.ConnectorAccess{Origin: endpoint.Scheme + "://" + endpoint.Host, Probe: profile.VerifyPath,
		Headers:      map[string]string{"Authorization": "value"},
		Verification: &ev1.ConnectorVerification{AccountKey: "account", PermissionKey: "permission", Permission: profile.VerifyPermission}}
	result, err := verifyReviewedAccess(ctx, client, access, fields)
	return ev1.RemoteResp{Verification: result.Verification, Account: result.Account}, err
}

func useRemoteCredential(ctx context.Context, r ev1.RemoteReq, client *http.Client, fields map[string]string) (ev1.RemoteResp, error) {
	access := ev1.ConnectorAccess{Headers: map[string]string{"Authorization": "value"}}
	if reviewed := r.Authorization.Access; reviewed != nil {
		access = *reviewed
	}
	if err := requireProtectedMCP(ctx, r, client, access); err != nil {
		return ev1.RemoteResp{}, err
	}
	client, err := connectorSecurityClient(client, access, fields)
	if err != nil {
		return ev1.RemoteResp{}, err
	}
	headers, secrets, err := connectorCredentialHeaders(access, fields)
	if err != nil {
		return ev1.RemoteResp{}, err
	}
	out, err := useRemoteHeaders(ctx, r, client, headers)
	if err != nil {
		// A hostile MCP peer can reflect its credential in a protocol error.
		if herrors.CodeOf(err) == herrors.CodeForbidden {
			return ev1.RemoteResp{}, herrors.New(herrors.CodeForbidden, "err.connector-sign-in-again")
		}
		return ev1.RemoteResp{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	raw, err := json.Marshal(out)
	if err != nil || slices.ContainsFunc(secrets, func(secret string) bool { return reflectsCredential(raw, secret) }) {
		return ev1.RemoteResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return out, nil
}

func requireProtectedMCP(ctx context.Context, r ev1.RemoteReq, client *http.Client, access ev1.ConnectorAccess) error {
	if !r.Authorization.Verify || access.MTLS != nil {
		return nil
	}
	withoutCredential := *client
	_, err := useRemoteHeaders(ctx, r, &withoutCredential, nil)
	if err == nil {
		return herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	if herrors.CodeOf(err) != herrors.CodeForbidden {
		return herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return nil
}

func reflectsCredential(raw []byte, secret string) bool {
	if secret == "" {
		return false
	}
	quoted, err := json.Marshal(secret)
	return err != nil || bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, quoted[1:len(quoted)-1])
}
