package v1

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var oauthClientRef = regexp.MustCompile(`^cred://builtin/platform/oauth-[a-z0-9][a-z0-9-]{0,55}$`)

func (p OAuthProfile) Valid(parse func(string) (*url.URL, error)) bool {
	origin, err := parse(p.Resource)
	if err != nil || len(p.Scopes) > 32 || slices.ContainsFunc(p.Scopes, InvalidOAuthScope) {
		return false
	}
	return p.validClient() && p.validFeatures() && p.validOrigins(origin, parse)
}

func (p OAuthProfile) validFeatures() bool {
	return (p.JWKS == "" || slices.Contains(p.Scopes, "openid")) &&
		(p.DeviceAuthorization == "" || p.ClientID != "" && p.JWKS == "") &&
		(p.VerifyPath+p.VerifyPermission == "" || slices.Contains(p.Scopes, p.VerifyPermission))
}

func (p OAuthProfile) validOrigins(origin *url.URL, parse func(string) (*url.URL, error)) bool {
	allowed := func(raw string) bool {
		u, err := parse(raw)
		return err == nil && u.Scheme == origin.Scheme && strings.EqualFold(u.Host, origin.Host)
	}
	return allowed(p.Issuer) && allowed(p.Authorization) && allowed(p.Token) &&
		!slices.ContainsFunc([]string{p.Registration, p.JWKS, p.DeviceAuthorization}, func(raw string) bool {
			return raw != "" && !allowed(raw)
		})
}

func (p OAuthProfile) validClient() bool {
	if !slices.Contains([]string{"", "query", "form_post"}, p.ResponseMode) {
		return false
	}
	if p.ClientID == "" {
		return p.RedirectURI+p.ClientSecretRef == ""
	}
	return ValidOAuthValue(p.ClientID) && ValidOAuthCallback(p.RedirectURI) &&
		(p.ClientSecretRef == "" || oauthClientRef.MatchString(p.ClientSecretRef))
}

func (d DeviceGrant) AllowsPrompt(issuer *url.URL) bool {
	return issuer != nil && issuer.Host != "" && d.promptURI(issuer, d.VerificationURI) &&
		(d.VerificationURIComplete == "" || d.promptURI(issuer, d.VerificationURIComplete))
}

func (d DeviceGrant) promptURI(issuer *url.URL, raw string) bool {
	if len(raw) > 2048 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.Scheme != "https" || !strings.EqualFold(u.Host, issuer.Host) {
		return false
	}
	return !strings.Contains(u.String(), d.DeviceCode) && !strings.Contains(u.Path, d.DeviceCode) &&
		!strings.Contains(decodedPromptQuery(u), d.DeviceCode)
}

func decodedPromptQuery(u *url.URL) string {
	query, err := url.QueryUnescape(u.RawQuery)
	if err != nil {
		return u.RawQuery
	}
	return query
}
