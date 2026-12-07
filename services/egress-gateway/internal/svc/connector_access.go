package svc

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func (c Credentials) connectorRead(ctx context.Context, r ev1.ConnectorReadReq) (ev1.ConnectorReadResp, error) {
	var out ev1.ConnectorReadResp
	route, query, ok := r.ReviewedRead()
	if !ok {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	client := c.connectorPeerClient(r.Access.Destination.Origin, r.Access.Destination.AccountOrigin)
	if client == nil {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	lease := cv1.AcquireConnectorReq{Binding: r.Binding, Verify: r.Verify, Destination: r.Access.Destination.Origin, Operation: "GET", Route: route}
	return withConnectorLease(ctx, c, lease, func(fields map[string]string) (ev1.ConnectorReadResp, error) {
		if r.Verify {
			return verifyReviewedAccess(ctx, client, r.Access, fields)
		}
		return readReviewedAccess(ctx, client, r.Access, connectorRead{route: route, query: query}, fields)
	})
}

func (c Credentials) connectorReadClient(origin string) *http.Client {
	return c.connectorPeerClient(origin, false)
}

func (c Credentials) connectorPeerClient(origin string, publicOnly bool) *http.Client {
	if c.ownFormHost(origin) {
		return nil
	}
	const route = "/mcp"
	endpoint := strings.TrimSuffix(origin, "/") + route
	if publicOnly || !localMCPAddress(endpoint) {
		return publicClient()
	}
	if socket := c.Local[endpoint]; socket != "" {
		return &http.Client{Timeout: 10 * time.Second, Transport: localTransport(socket),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return nil
}

func readReviewedAccess(ctx context.Context, client *http.Client, access ev1.ConnectorAccess, call connectorRead,
	fields map[string]string) (ev1.ConnectorReadResp, error) {
	client, err := connectorSecurityClient(client, access, fields)
	if err != nil {
		return ev1.ConnectorReadResp{}, err
	}
	headers, values, err := connectorCredentialHeaders(access, fields)
	if err != nil {
		return ev1.ConnectorReadResp{}, err
	}
	call.origin, call.headers, call.projection = access.Destination.Origin, headers, access.Destination.Projection()
	headers.Set("Accept", "application/json")
	if call.projection == ev1.GitRefsResponse {
		headers.Set("Accept", "text/plain")
	}
	return readConnectorPeer(ctx, client, call, values)
}

func connectorCredentialHeaders(access ev1.ConnectorAccess, fields map[string]string) (http.Header, []string, error) {
	headers := make(http.Header, len(access.Application.Headers)+len(access.Application.FixedHeaders)+1)
	access.Application.SetPeerHeaders(headers)
	values := connectorResponseSecrets(access, fields)
	for header, name := range access.Application.Headers {
		value := fields[name]
		if value == "" && access.Verification.MayOmit(name) {
			continue
		}
		if !validConnectorCredential(value) {
			return nil, nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		values = append(values, value)
		if header == "Authorization" {
			value = "Bearer " + value
		}
		headers.Set(header, value)
	}
	if basic := access.Application.Basic; basic != nil {
		username, password := fields[basic.Username], fields[basic.Password]
		if !validConnectorCredential(username) || !validConnectorCredential(password) || strings.ContainsRune(username, ':') {
			return nil, nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
		headers.Set("Authorization", "Basic "+encoded)
		values = append(values, username, password, encoded)
	}
	for header, value := range access.Application.FixedHeaders {
		headers.Set(header, strconv.FormatBool(value))
	}
	return headers, values, nil
}

func validConnectorCredential(value string) bool {
	return value != "" && !strings.ContainsFunc(value, func(c rune) bool { return c < ' ' || c == 0x7f })
}

func connectorResponseSecrets(access ev1.ConnectorAccess, fields map[string]string) []string {
	var secrets []string
	if p := access.Application.MTLS; p != nil {
		for _, name := range p.BinaryFields() {
			secrets = append(secrets, binarySecretForms(fields[name])...)
		}
		if p.Password != "" {
			secrets = append(secrets, fields[p.Password])
		}
	}
	if p := access.Application.Signature; p != nil {
		secrets = append(secrets, fields[p.Key])
	}
	return secrets
}

func binarySecretForms(encoded string) []string {
	forms := []string{encoded}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err == nil && len(raw) != 0 {
		forms = append(forms, string(raw))
	}
	clear(raw)
	return forms
}
