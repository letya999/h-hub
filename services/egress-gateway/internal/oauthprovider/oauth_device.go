package oauthprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func oauthDeviceGrant(ctx context.Context, client *http.Client, grant ev1.OAuthProviderReq, secret string) (ev1.OAuthProviderResp, error) {
	form, err := grant.DeviceForm(secret != "")
	if err != nil {
		return ev1.OAuthProviderResp{}, fmt.Errorf("prepare device grant: %w", err)
	}
	if grant.Action == "device-start" {
		return startDeviceGrant(ctx, client, grant, form, secret)
	}
	return pollDeviceGrant(ctx, client, grant, form, secret)
}

func startDeviceGrant(ctx context.Context, client *http.Client, grant ev1.OAuthProviderReq,
	form url.Values, secret string) (ev1.OAuthProviderResp, error) {
	var out ev1.OAuthProviderResp
	raw, status, err := postOAuthGrant(ctx, client, grant.Profile.DeviceAuthorization, form, []string{grant.ClientID, secret})
	if err != nil {
		return out, err
	}
	defer clear(raw)
	if status != http.StatusOK {
		return out, oauthGrantRefusal(status)
	}
	var device ev1.DeviceGrant
	if json.Unmarshal(raw, &device) != nil || !device.Valid() {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if device.Interval == 0 {
		device.Interval = 5
	}
	return ev1.OAuthProviderResp{Device: &device}, nil
}

func pollDeviceGrant(ctx context.Context, client *http.Client, grant ev1.OAuthProviderReq,
	form url.Values, secret string) (ev1.OAuthProviderResp, error) {
	raw, status, err := postOAuthGrant(ctx, client, grant.Profile.Token, form, []string{grant.ClientID, secret})
	if err != nil {
		return ev1.OAuthProviderResp{}, err
	}
	defer clear(raw)
	if status == http.StatusOK {
		return deviceAccessToken(raw, grant.Profile.Scopes)
	}
	var failure struct{ Error string }
	if status == http.StatusBadRequest && json.Unmarshal(raw, &failure) == nil {
		switch failure.Error {
		case "authorization_pending", "slow_down", "access_denied", "expired_token":
			return ev1.OAuthProviderResp{Outcome: failure.Error}, nil
		}
	}
	return ev1.OAuthProviderResp{}, oauthGrantRefusal(status)
}

func postOAuthGrant(ctx context.Context, client *http.Client, endpoint string, form url.Values,
	basic []string) ([]byte, int, error) {
	if basic[1] != "" {
		form.Del("client_id")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, 0, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic[1] != "" {
		req.SetBasicAuth(url.QueryEscape(basic[0]), url.QueryEscape(basic[1]))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	defer resp.Body.Close() //nolint:errcheck // result and response bounds are checked below
	const max = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || len(raw) > max {
		return nil, 0, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return raw, resp.StatusCode, nil
}

func deviceAccessToken(raw []byte, scopes []string) (ev1.OAuthProviderResp, error) {
	token, err := decodeOAuthToken(raw, scopes)
	if err != nil {
		return ev1.OAuthProviderResp{}, err
	}
	token.IDToken = ""
	return ev1.OAuthProviderResp{Token: token}, nil
}
