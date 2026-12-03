package v1

import (
	"net/url"
	"regexp"
	"strings"

	herrors "github.com/letya999/h-hub/shared/errors"
)

var oauthVerifier = regexp.MustCompile(`^[A-Za-z0-9_.~-]{43,128}$`)

type ProviderRequest struct {
	Profile                                          OAuthProfile
	Action                                           string
	ClientID, Callback, Code, Verifier, RefreshToken string
	Nonce                                            string `json:",omitempty"`
	DeviceCode                                       string `json:",omitempty"`
}

func ValidOAuthCallback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || u.EscapedPath() != ConnectorOAuthCallback || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	u.Path, u.RawPath = "", ""
	_, err = ParseFormOrigin(u.String())
	return err == nil
}

func (r ProviderRequest) GrantForm() (url.Values, error) {
	if !ValidOAuthValue(r.ClientID) || r.Profile.ClientID != "" && r.ClientID != r.Profile.ClientID {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	form := url.Values{"client_id": {r.ClientID}, "resource": {r.Profile.Resource}}
	switch r.Action {
	case "exchange":
		if err := checkOAuthCode(r); err != nil {
			return nil, err
		}
		form.Set("grant_type", "authorization_code")
		form.Set("redirect_uri", r.Callback)
		form.Set("code", r.Code)
		form.Set("code_verifier", r.Verifier)
	case "refresh":
		if !ValidOAuthValue(r.RefreshToken) || r.Code+r.Verifier+r.Callback != "" {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", r.RefreshToken)
	default:
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return form, nil
}

func checkOAuthCode(r ProviderRequest) error {
	if !ValidOAuthCallback(r.Callback) || !ValidOAuthValue(r.Code) || !oauthVerifier.MatchString(r.Verifier) || r.RefreshToken != "" {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if r.Profile.ClientID != "" && r.Callback != r.Profile.RedirectURI ||
		r.Profile.JWKS != "" && !ValidOAuthValue(r.Nonce) {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return nil
}

func (r ProviderRequest) RegisteredClient() (string, error) {
	if !ValidOAuthCallback(r.Callback) || r.ClientID+r.Code+r.Verifier+r.RefreshToken+r.Nonce+r.DeviceCode != "" {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if r.Profile.ClientID != "" && r.Callback == r.Profile.RedirectURI {
		return r.Profile.ClientID, nil
	}
	if r.Profile.ClientID != "" || r.Profile.Registration == "" {
		return "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return "", nil
}

func (r ProviderRequest) DeviceForm(secretPresent bool) (url.Values, error) {
	p := r.Profile
	if !r.deviceClient(secretPresent) {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	form := url.Values{"client_id": {r.ClientID}, "resource": {p.Resource}}
	if r.Action == "device-start" && r.DeviceCode == "" {
		if len(p.Scopes) != 0 {
			form.Set("scope", strings.Join(p.Scopes, " "))
		}
		return form, nil
	}
	if r.Action != "device-poll" || !ValidOAuthValue(r.DeviceCode) {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	form.Set("device_code", r.DeviceCode)
	return form, nil
}

func (r ProviderRequest) deviceClient(secretPresent bool) bool {
	return r.Profile.DeviceAuthorization != "" && r.ClientID == r.Profile.ClientID && r.ClientID != "" &&
		secretPresent == (r.Profile.ClientSecretRef != "") && r.Callback+r.Code+r.Verifier+r.RefreshToken+r.Nonce == ""
}
