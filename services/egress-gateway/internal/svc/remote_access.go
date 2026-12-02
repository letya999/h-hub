package svc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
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
	token, err := c.Tokens.Token(ctx, "credential-broker")
	if err != nil {
		return out, fmt.Errorf("broker token for remote MCP: %w", err)
	}
	broker := cv1.Client{T: cv1.HTTP{C: httpapi.NewClientTimeout(c.Broker, token, 10*time.Second)}}
	a := r.Authorization
	lease, err := broker.AcquireConnector(ctx, cv1.AcquireConnectorReq{Binding: a.Binding, Verify: a.Verify})
	if err != nil {
		return out, fmt.Errorf("lease remote MCP token: %w", err)
	}
	out, callErr := useAuthorizedRemote(ctx, r, client, lease.Fields)
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, revokeErr := broker.Revoke(settle, cv1.RevokeReq{Lease: lease.Lease})
	return out, errors.Join(callErr, revokeErr)
}

func useAuthorizedRemote(ctx context.Context, r ev1.RemoteReq, client *http.Client, fields map[string]string) (ev1.RemoteResp, error) {
	access := ev1.ConnectorAccess{Headers: map[string]string{"Authorization": "value"}}
	if reviewed := r.Authorization.Access; reviewed != nil {
		access = *reviewed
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

func reflectsCredential(raw []byte, secret string) bool {
	quoted, err := json.Marshal(secret)
	return err != nil || bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, quoted[1:len(quoted)-1])
}
