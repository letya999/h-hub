package svc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	mcptools "github.com/letya999/h-hub/contracts/worker/mcp"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func reviewedRemoteAccess(r ev1.RemoteReq) (ev1.ConnectorAccess, bool) {
	a := r.Authorization
	if a == nil || r.DiscoverOAuth || a.Verify && r.Tool != "" {
		return ev1.ConnectorAccess{}, false
	}
	access, ok := boundRemoteAccess(a)
	return access, ok && access.Destination.Kind == ev1.DestinationRemoteMCP && access.Destination.RemoteEndpoint == r.URL
}

func boundRemoteAccess(a *ev1.RemoteAuthorization) (ev1.ConnectorAccess, bool) {
	if a.Access != nil {
		return *a.Access, a.Profile == nil && a.Access.Binds(a.Binding)
	}
	p, b := a.Profile, a.Binding
	if p == nil || !approvedOAuthProfile(*p) || !b.Valid() || b.Fields != "" || b.Scope != p.Scope() {
		return ev1.ConnectorAccess{}, false
	}
	access := ev1.OAuthConnectorAccess(*p)
	return access, access.Valid()
}

func (c Credentials) remoteAuthorized(ctx context.Context, r ev1.RemoteReq, client *http.Client) (ev1.RemoteResp, error) {
	access, ok := reviewedRemoteAccess(r)
	if !ok {
		return ev1.RemoteResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	a := r.Authorization
	lease := cv1.AcquireConnectorReq{Binding: a.Binding, Verify: a.Verify, InspectInventory: !a.Verify && r.Tool == "", Destination: r.URL, Operation: "mcp", Route: r.Tool}
	return withConnectorLease(ctx, c, lease, func(fields map[string]string) (ev1.RemoteResp, error) {
		return useAuthorizedRemote(ctx, r, client, access, fields)
	})
}

func verifyRemoteMCPAccess(ctx context.Context, r ev1.RemoteReq, client *http.Client,
	access ev1.ConnectorAccess, fields map[string]string) cv1.ConnectorOutcome {
	bound, err := connectorSecurityClient(client, access, fields)
	if err != nil {
		return cv1.ConnectorRejected
	}
	headers, _, err := connectorCredentialHeaders(access, fields)
	if err != nil {
		return cv1.ConnectorRejected
	}
	anonymous := r
	anonymous.Authorization = nil
	if _, err := useRemoteHeaders(ctx, anonymous, bound, nil); err == nil {
		return cv1.ConnectorReviewRequired
	}
	if _, err := useRemoteHeaders(ctx, r, bound, headers); err == nil {
		return cv1.ConnectorAuthenticated
	} else if herrors.CodeOf(err) == herrors.CodeForbidden {
		return cv1.ConnectorRejected
	} else if herrors.CodeOf(err) == herrors.CodeUnavailable {
		return cv1.ConnectorUnavailable
	}
	return cv1.ConnectorUncertain
}

func useAuthorizedRemote(ctx context.Context, r ev1.RemoteReq, client *http.Client,
	access ev1.ConnectorAccess, fields map[string]string) (ev1.RemoteResp, error) {
	if r.Authorization.Verify {
		if !access.CanVerify() {
			outcome := verifyRemoteMCPAccess(ctx, r, client, access, fields)
			return ev1.RemoteResp{Verification: outcome}, nil
		}
		result, err := verifyReviewedAccess(ctx, client, access, fields)
		return ev1.RemoteResp{Verification: result.Verification, Account: result.Account, AccountLabel: result.AccountLabel, NeededField: result.NeededField}, err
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
		if mcptools.IsInventoryChange(err) {
			return ev1.RemoteResp{}, err
		}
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
	if secret == "" {
		return false
	}
	quoted, err := json.Marshal(secret)
	return err != nil || bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, quoted[1:len(quoted)-1])
}
