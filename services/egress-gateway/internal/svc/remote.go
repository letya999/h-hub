package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	mcptools "github.com/letya999/h-hub/contracts/worker/mcp"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func remoteURL(raw string) (string, error) {
	u, err := parseRemoteURL(raw)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

func parseRemoteURL(raw string) (*url.URL, error) {
	u, err := publicURL(raw)
	if err != nil || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(raw, "{}") {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return u, nil
}

func directRemote(raw, auth string) (ev1.CatalogRecord, error) {
	endpoint, err := remoteURL(raw)
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	out := remoteCatalogRecord(endpoint)
	if auth == "" {
		return out, nil
	}
	access := &ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint}}
	switch auth {
	case "bearer":
		access.Application.Headers = map[string]string{"Authorization": "api_key"}
	case "basic":
		access.Application.Basic = &ev1.ConnectorBasic{Username: "username", Password: "password"}
	default:
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	out.Name = strings.TrimPrefix(digestOf([]byte(endpoint+"\x00"+auth)), "sha256:")
	out.Access = access
	return out, nil
}

func remoteCatalogRecord(endpoint string) ev1.CatalogRecord {
	return ev1.CatalogRecord{Source: "remote", Name: strings.TrimPrefix(digestOf([]byte(endpoint)), "sha256:"), Version: "1", RemoteURL: endpoint}
}

func (c Credentials) remoteMCP(ctx context.Context, r ev1.RemoteReq) (ev1.RemoteResp, error) {
	if r.SSE != nil && (!r.SSE.Valid(r.URL) || r.DiscoverOAuth) {
		return ev1.RemoteResp{}, connectorUnsupportedProtocol("sse")
	}
	client, err := c.remoteClient(r.URL)
	if err != nil {
		return ev1.RemoteResp{}, err
	}
	if r.Authorization != nil {
		return c.remoteAuthorized(ctx, r, client)
	}
	return useRemoteHeaders(ctx, r, client, nil)
}

func (c Credentials) remoteClient(endpoint string) (*http.Client, error) {
	if c.ownFormHost(endpoint) {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	client := publicClient()
	if localMCPAddress(endpoint) {
		socket := c.Local[endpoint]
		if socket == "" {
			return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		client.Transport = localTransport(socket)
		return client, nil
	}
	if _, err := remoteURL(endpoint); err != nil {
		return nil, err
	}
	if endpoint == c.Private.Endpoint {
		client.Transport = &http.Transport{DialContext: c.Private.dial, DisableKeepAlives: true}
	}
	return client, nil
}

func useRemoteHeaders(ctx context.Context, r ev1.RemoteReq, client *http.Client, headers http.Header) (ev1.RemoteResp, error) {
	var out ev1.RemoteResp
	metadataClient := *client
	client.Transport = mcpPeer{RoundTripper: client.Transport, endpoint: r.URL, sse: r.SSE, headers: headers, authorized: r.Authorization != nil}
	transport := reviewedMCPTransport(r, client, &metadataClient, headers)
	if r.Tool == "" {
		return probeRemote(ctx, transport)
	}
	res, err := mcptools.Call(ctx, transport, r.Inventory, &mcp.CallToolParams{Name: r.Tool, Arguments: r.Arguments})
	if err != nil {
		if mcptools.IsInventoryChange(err) {
			return out, fmt.Errorf("review MCP inventory: %w", err)
		}
		if herrors.CodeOf(err) == herrors.CodeForbidden {
			return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		return out, herrors.Wrap(herrors.CodeConflict, "err.stale", err)
	}
	out.Result, err = json.Marshal(res)
	if err != nil || len(out.Result) > maxResponse/2 {
		return ev1.RemoteResp{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return out, nil
}

func reviewedMCPTransport(r ev1.RemoteReq, client, metadata *http.Client, headers http.Header) mcp.Transport {
	if r.SSE != nil {
		return &mcp.SSEClientTransport{Endpoint: r.URL, HTTPClient: client}
	}
	transport := &mcp.StreamableClientTransport{Endpoint: r.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}
	if r.Tool == "" && r.DiscoverOAuth && len(headers) == 0 {
		transport.OAuthHandler = &remoteOAuthProbe{client: metadata}
	}
	return transport
}

func probeRemote(ctx context.Context, transport mcp.Transport) (ev1.RemoteResp, error) {
	found, err := mcptools.Probe(ctx, transport)
	if err != nil {
		if herrors.CodeOf(err) == herrors.CodeForbidden {
			return ev1.RemoteResp{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		var oauth *remoteOAuthRequired
		if errors.As(err, &oauth) {
			return ev1.RemoteResp{OAuth: &oauth.details}, nil
		}
		return ev1.RemoteResp{}, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
	}
	schemas, err := found.Schemas()
	if err != nil {
		return ev1.RemoteResp{}, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	return ev1.RemoteResp{Inventory: found.Digest, Schemas: schemas, Descriptions: found.DescriptionsFor(schemas), ReadOnly: found.ReadOnlyFor(schemas)}, nil
}

type mcpPeer struct {
	http.RoundTripper
	endpoint   string
	sse        *ev1.SSEMessages
	headers    http.Header
	authorized bool
}

func (t mcpPeer) RoundTrip(r *http.Request) (*http.Response, error) {
	if !t.allows(r) {
		return nil, fmt.Errorf("MCP changed its reviewed endpoint: %w", herrors.New(herrors.CodeForbidden, "err.tool-denied"))
	}
	if len(t.headers) != 0 {
		r = r.Clone(r.Context())
		for header, value := range t.headers {
			r.Header[header] = slices.Clone(value)
		}
	}
	resp, err := t.RoundTripper.RoundTrip(r)
	if err != nil {
		return nil, fmt.Errorf("dial MCP peer: %w", err)
	}
	if t.authorized && slices.Contains([]int{http.StatusUnauthorized, http.StatusForbidden}, resp.StatusCode) {
		return nil, errors.Join(herrors.New(herrors.CodeForbidden, "err.tool-denied"), resp.Body.Close())
	}
	resp.Body = limitedMCPBody{io.LimitReader(resp.Body, maxResponse), resp.Body}
	return resp, nil
}

func (t mcpPeer) allows(r *http.Request) bool {
	if t.sse == nil || r.Method == http.MethodGet {
		return r.URL.String() == t.endpoint
	}
	stream, err := url.Parse(t.endpoint)
	return err == nil && r.Method == http.MethodPost && t.sse.AllowsPost(stream, r.URL)
}

type limitedMCPBody struct {
	io.Reader
	io.Closer
}
