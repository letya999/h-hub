package svc

import (
	"context"
	"net/http"
	"net/url"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func (c Credentials) webSearch(ctx context.Context, req ev1.WebSearchReq) (ev1.WebSearchResp, error) {
	var out ev1.WebSearchResp
	if !req.Valid() {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	p := c.WebSearch
	if p.Endpoint == "" || p.Validate() != nil {
		return out, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	address, err := url.Parse(p.Endpoint)
	if err != nil {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	client := c.connectorReadClient("https://" + address.Host)
	if client == nil {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	address.RawQuery = url.Values{"format": {"json"}, "q": {req.Query}}.Encode()
	if p.CredentialRef == "" {
		return fetchWebSearch(ctx, client, address.String(), p.Header, "")
	}
	return withBrokerLease(ctx, c, false, func(broker cv1.Client) (cv1.AcquireResp, error) {
		return broker.Acquire(ctx, cv1.AcquireReq{Ref: p.CredentialRef})
	}, func(fields map[string]string) (ev1.WebSearchResp, error) {
		return fetchWebSearch(ctx, client, address.String(), p.Header, fields["value"])
	})
}

func fetchWebSearch(ctx context.Context, client *http.Client, address, header, credential string) (ev1.WebSearchResp, error) {
	headers := http.Header{"Accept": {"application/json"}}
	if header != "" {
		if !validConnectorCredential(credential) {
			return ev1.WebSearchResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		applied := credential
		if header == "Authorization" {
			applied = "Bearer " + credential
		}
		headers.Set(header, applied)
	}
	raw, err := downloadLimit(ctx, client, address, headers, connectorResponseLimit)
	if err != nil {
		return ev1.WebSearchResp{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	wrappedValue, operationErr := ev1.ProjectWebSearch(raw, credential)
	return wrappedValue, herrors.Context("fetch web search", operationErr)
}
