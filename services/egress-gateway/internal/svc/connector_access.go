package svc

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"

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
	return withConnectorLease(ctx, c, cv1.AcquireConnectorReq{Binding: r.Binding, Verify: r.Verify}, func(fields map[string]string) (ev1.ConnectorReadResp, error) {
		return readReviewedAccess(ctx, publicClient(), r.Access, connectorRead{route: route, query: query}, fields)
	})
}

func readReviewedAccess(ctx context.Context, client *http.Client, access ev1.ConnectorAccess, call connectorRead,
	fields map[string]string) (ev1.ConnectorReadResp, error) {
	headers, values, err := connectorCredentialHeaders(access, fields)
	if err != nil {
		return ev1.ConnectorReadResp{}, err
	}
	headers.Set("Accept", "application/json")
	call.origin, call.headers = access.Origin, headers
	status, body, err := readConnectorPeer(ctx, client, call, values)
	return ev1.ConnectorReadResp{Status: status, Body: body}, err
}

func connectorCredentialHeaders(access ev1.ConnectorAccess, fields map[string]string) (http.Header, []string, error) {
	headers := make(http.Header, len(access.Headers)+len(access.FixedHeaders)+1)
	values := make([]string, 0, len(fields))
	for header, name := range access.Headers {
		value := fields[name]
		if !validConnectorCredential(value) {
			return nil, nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		values = append(values, value)
		if header == "Authorization" {
			value = "Bearer " + value
		}
		headers.Set(header, value)
	}
	if basic := access.Basic; basic != nil {
		username, password := fields[basic.Username], fields[basic.Password]
		if !validConnectorCredential(username) || !validConnectorCredential(password) || strings.ContainsRune(username, ':') {
			return nil, nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
		headers.Set("Authorization", "Basic "+encoded)
		values = append(values, username, password, encoded)
	}
	for header, value := range access.FixedHeaders {
		headers.Set(header, strconv.FormatBool(value))
	}
	return headers, values, nil
}

func validConnectorCredential(value string) bool {
	return value != "" && !strings.ContainsFunc(value, func(c rune) bool { return c < ' ' || c == 0x7f })
}
