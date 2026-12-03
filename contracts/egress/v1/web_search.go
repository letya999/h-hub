package v1

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const WebSearchOp = "WebSearch"

type WebSearchProvider struct {
	Adapter       string `json:"adapter,omitempty" yaml:"adapter"`
	Endpoint      string `json:"endpoint,omitempty" yaml:"endpoint"`
	CredentialRef string `json:"credential_ref,omitempty" yaml:"credential_ref"`
	Header        string `json:"header,omitempty" yaml:"header"`
}

var searchCredential = regexp.MustCompile(`^cred://builtin/platform/[a-z][a-z0-9-]{0,62}$`)

func ParseWebSearchProvider(raw string) (WebSearchProvider, error) {
	var provider WebSearchProvider
	if raw == "" {
		return provider, nil
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&provider); err != nil || decoder.Decode(new(any)) != io.EOF {
		return provider, fmt.Errorf("invalid web search provider encoding")
	}
	return provider, provider.Validate()
}

func (p WebSearchProvider) Validate() error {
	if p == (WebSearchProvider{}) {
		return nil
	}
	address, err := url.Parse(p.Endpoint)
	if err != nil || p.Adapter != "searxng-json" || strings.Contains(p.Endpoint, "$") || !validCredentialEndpoint(p.Endpoint) ||
		address.RawPath != "" || !ConnectorRoute(address.Path) {
		return fmt.Errorf("invalid HTTPS web search provider")
	}
	if p.CredentialRef == "" && p.Header == "" || searchCredential.MatchString(p.CredentialRef) && validConnectorHeader(p.Header) {
		return nil
	}
	return fmt.Errorf("invalid web search credential binding")
}

func (p WebSearchProvider) Encode() (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("encode web search provider: %w", err)
	}
	return string(raw), nil
}

type WebSearchReq struct {
	Query         string `json:"query"`
	DispatchProof string `json:"dispatch_proof,omitempty"`
}

func (r WebSearchReq) Valid() bool {
	return len(r.Query) <= 512 && strings.TrimSpace(r.Query) != "" && !strings.ContainsFunc(r.Query, unicode.IsControl)
}

type WebSearchResult struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Excerpt string `json:"content"`
}

type WebSearchResp struct {
	Results []WebSearchResult `json:"results"`
}

func ProjectWebSearch(raw []byte, credential string) (WebSearchResp, error) {
	out := WebSearchResp{Results: make([]WebSearchResult, 0, 8)}
	var upstream WebSearchResp
	if err := json.Unmarshal(raw, &upstream); err != nil || upstream.Results == nil {
		return out, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	for _, hit := range upstream.Results {
		if hit.exposes(credential) {
			return WebSearchResp{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
		}
		if hit.Valid() && len(out.Results) < 8 {
			out.Results = append(out.Results, hit)
		}
	}
	return out, nil
}

func (hit WebSearchResult) Valid() bool {
	if len(hit.URL) > 1024 || len(hit.Title) == 0 || len(hit.Title) > 400 || len(hit.Excerpt) > 1200 {
		return false
	}
	address, err := url.Parse(hit.URL)
	return err == nil && (address.Scheme == "https" || address.Scheme == "http") && address.Host != "" && address.User == nil
}

func (hit WebSearchResult) exposes(credential string) bool {
	if credential == "" {
		return false
	}
	for _, field := range []string{hit.URL, hit.Title, hit.Excerpt} {
		if strings.Contains(field, credential) || strings.Contains(field, base64.RawURLEncoding.EncodeToString([]byte(credential))) {
			return true
		}
	}
	return false
}

func (r WebSearchReq) VerifyDispatch(key ed25519.PublicKey, now time.Time, call string) error {
	proof := r.DispatchProof
	r.DispatchProof = ""
	return verifyDispatch(key, now, proof, dispatchFrame{WebSearchOp, call, r})
}

func (c Client) WebSearch(ctx context.Context, r WebSearchReq, key string) (WebSearchResp, error) {
	var out WebSearchResp
	r.DispatchProof = ""
	proof, err := c.Dispatch.sign(dispatchFrame{WebSearchOp, key, r})
	if err != nil {
		return out, err
	}
	r.DispatchProof = proof
	err = c.call(ctx, "WebSearch", r, &out, key)
	return out, err
}
