package svc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

type registryAuth struct {
	host, service, scope string
}

func (r *imageRegistry) manifestPayload(ref string) ([]byte, error) {
	address := r.base + "/manifests/" + ref
	req, err := http.NewRequestWithContext(r.ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("OCI manifest request: %w", err)
	}
	req.Header = r.header
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch OCI manifest: %w", err)
	}
	if resp.StatusCode != http.StatusUnauthorized || r.header.Get("Authorization") != "" {
		return readDownload(resp, maxResponse)
	}
	if err := resp.Body.Close(); err != nil {
		return nil, fmt.Errorf("close OCI challenge response: %w", err)
	}
	token, err := r.pullToken(resp.Header)
	if err != nil {
		return nil, err
	}
	r.header = r.header.Clone()
	r.header.Set("Authorization", "Bearer "+token)
	return download(r.ctx, r.client, address, r.header)
}

func (r *imageRegistry) pullToken(header http.Header) (string, error) {
	address, err := r.auth.tokenAddress(header)
	if err != nil {
		return "", err
	}
	raw, err := downloadLimit(r.ctx, r.client, address, nil, 32<<10)
	if err != nil {
		return "", fmt.Errorf("fetch OCI pull token: %w", err)
	}
	var response struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return "", fmt.Errorf("invalid OCI pull token response")
	}
	token := response.Token
	if token == "" {
		token = response.AccessToken
	}
	if token == "" || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n") ||
		response.AccessToken != "" && response.AccessToken != token {
		return "", fmt.Errorf("invalid OCI pull token")
	}
	return token, nil
}

func (a registryAuth) tokenAddress(header http.Header) (string, error) {
	challenges, err := oauthex.ParseWWWAuthenticate(header.Values("WWW-Authenticate"))
	if err != nil {
		return "", fmt.Errorf("invalid OCI registry challenge")
	}
	var realm *url.URL
	for _, challenge := range challenges {
		if challenge.Scheme != "bearer" {
			continue
		}
		u, err := publicURL(challenge.Params["realm"])
		if err != nil || realm != nil || u.Host != a.host || u.RawQuery != "" || u.ForceQuery ||
			challenge.Params["service"] != a.service || challenge.Params["scope"] != a.scope {
			return "", fmt.Errorf("OCI registry challenge outside approved pull scope")
		}
		realm = u
	}
	if realm == nil {
		return "", fmt.Errorf("OCI registry did not offer a Bearer challenge")
	}
	realm.RawQuery = url.Values{"service": {a.service}, "scope": {a.scope}}.Encode()
	return realm.String(), nil
}
