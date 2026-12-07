package v1

import (
	"regexp"
	"slices"
	"strings"
)

var oauthBearer = regexp.MustCompile(`^[A-Za-z0-9._~+/\-]+=*$`)

type DeviceGrant struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int64  `json:"expires_in"`
	Interval                int64  `json:"interval"`
}

type OAuthToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope,omitempty"`
	IDToken      string `json:"id_token,omitempty"`
	Subject      string `json:"subject,omitempty"`
}

func ValidOAuthValue(v string) bool {
	return v != "" && len(v) <= 8192 && !strings.ContainsFunc(v, func(r rune) bool { return r < '!' || r > '~' })
}

func (t OAuthToken) ValidFor(scopes []string) bool {
	if !strings.EqualFold(t.TokenType, "Bearer") || t.ExpiresIn <= 0 || t.ExpiresIn > 365*86400 ||
		!ValidOAuthValue(t.AccessToken) || !oauthBearer.MatchString(t.AccessToken) ||
		t.RefreshToken != "" && !ValidOAuthValue(t.RefreshToken) {
		return false
	}
	granted := strings.Fields(t.Scope)
	if len(granted) == 0 {
		return true // OAuth omits scope when it equals the request.
	}
	return !slices.ContainsFunc(granted, InvalidOAuthScope) &&
		slices.Equal(slices.Sorted(slices.Values(granted)), slices.Sorted(slices.Values(scopes)))
}

func (d DeviceGrant) Valid() bool {
	return ValidOAuthValue(d.DeviceCode) && ValidOAuthValue(d.UserCode) && len(d.UserCode) <= 64 &&
		d.ExpiresIn > 0 && d.ExpiresIn <= 900 && d.Interval >= 0 && d.Interval <= 120
}

func ValidOptionalHeaderFields(headers map[string]string, fields []string, otherAuth bool) bool {
	if len(fields) > len(headers) {
		return false
	}
	optional := 0
	for header, field := range headers {
		if !slices.Contains(fields, field) {
			continue
		}
		if slices.Contains([]string{"authorization", "cookie"}, strings.ToLower(header)) {
			return false
		}
		optional++
	}
	return optional == len(fields) && (optional < len(headers) || otherAuth)
}

func InvalidOAuthScope(scope string) bool {
	return len(scope) == 0 || len(scope) > 128 || strings.ContainsFunc(scope, func(r rune) bool {
		return r < '!' || r > '~' || r == '"' || r == '\\'
	})
}
