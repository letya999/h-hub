package svc

import (
	"context"
	"net/http"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/services/egress-gateway/internal/oauthprovider"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func (c Credentials) remoteOAuthProvider(ctx context.Context, r ev1.OAuthProviderReq) (ev1.OAuthProviderResp, error) {
	client, err := c.remoteClient(r.Profile.Resource)
	if err != nil {
		return ev1.OAuthProviderResp{}, err
	}
	if r.Profile.ClientSecretRef == "" || r.Action == "register" {
		return useOAuthProvider(ctx, client, r)
	}
	if !approvedOAuthProfile(r.Profile) {
		return ev1.OAuthProviderResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return withBrokerLease(ctx, c, false, func(broker cv1.Client) (cv1.AcquireResp, error) {
		return broker.Acquire(ctx, cv1.AcquireReq{Ref: r.Profile.ClientSecretRef})
	}, func(fields map[string]string) (ev1.OAuthProviderResp, error) {
		secret := fields["value"]
		if !ev1.ValidOAuthValue(secret) {
			return ev1.OAuthProviderResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		return grantOAuthProvider(ctx, client, r, secret)
	})
}

func useOAuthProvider(ctx context.Context, client *http.Client, r ev1.OAuthProviderReq) (ev1.OAuthProviderResp, error) {
	return grantOAuthProvider(ctx, client, r, "")
}

func grantOAuthProvider(ctx context.Context, client *http.Client, r ev1.OAuthProviderReq, secret string) (ev1.OAuthProviderResp, error) {
	if !approvedOAuthProfile(r.Profile) {
		return ev1.OAuthProviderResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	out, err := oauthprovider.Grant(ctx, client, r, secret)
	if out.Device != nil && !allowedDevicePrompt(r.Profile, *out.Device) {
		return ev1.OAuthProviderResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return out, err //nolint:wrapcheck // the grant handler labels refusal
}

func allowedDevicePrompt(profile ev1.RemoteOAuth, grant ev1.DeviceGrant) bool {
	issuer, err := oauthEndpoint(profile.Issuer)
	return err == nil && grant.AllowsPrompt(issuer)
}

func approvedOAuthProfile(p ev1.RemoteOAuth) bool {
	return p.Valid(oauthEndpoint) && (p.VerifyPath+p.VerifyPermission == "" || ev1.ConnectorRoute(p.VerifyPath))
}
