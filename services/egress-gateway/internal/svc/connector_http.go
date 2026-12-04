package svc

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const connectorResponseLimit = 128 << 10

// TLS alert certificate_required is the peer's explicit rejection of an empty certificate list.
const tlsCertificateRequired = tls.AlertError(116)

var errConnectorCertificateRequired = errors.New("connector peer requires a client certificate")

type connectorRead struct {
	origin, route, query string
	projection           string
	headers              http.Header
}

// readConnectorPeer performs a bounded read against one reviewed peer. No
// caller-supplied URL, Host, or access header is forwarded to another origin.
func readConnectorPeer(ctx context.Context, client *http.Client, call connectorRead, secrets []string) (ev1.ConnectorReadResp, error) {
	var out ev1.ConnectorReadResp
	resp, err := requestConnectorPeer(ctx, client, call)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close() //nolint:errcheck // the bounded read owns the response
	out.Status = resp.StatusCode
	if resp.StatusCode == http.StatusOK {
		if call.projection == ev1.GitRefsResponse {
			out.GitRefs, err = readGitRefs(resp.Body, call.route, secrets)
		} else {
			out.Body, err = readConnectorResponse(resp.Body, secrets)
		}
	}
	return out, err
}

func requestConnectorPeer(ctx context.Context, client *http.Client, call connectorRead) (*http.Response, error) {
	endpoint, err := connectorReadURL(call)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	req.Header = call.headers.Clone()
	noRedirects := *client
	noRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noRedirects.Do(req)
	if requiresConnectorCertificate(err) {
		return nil, errConnectorCertificateRequired
	}
	if err != nil {
		return nil, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return resp, nil
}

func requiresConnectorCertificate(err error) bool {
	if errors.Is(err, tlsCertificateRequired) {
		return true
	}
	// Go exposes alerts received after the handshake as remote net.OpError values.
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "remote error" && op.Err.Error() == tlsCertificateRequired.Error()
}

func connectorReadURL(call connectorRead) (string, error) {
	if !ev1.ConnectorRoute(call.route) || !ev1.ConnectorOrigin(call.origin) && cv1.ParseLoopbackOAuthEndpoint(call.origin) == nil {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	resource := url.URL{Path: call.route, RawQuery: call.query}
	return strings.TrimSuffix(call.origin, "/") + resource.RequestURI(), nil
}

func readConnectorResponse(body io.Reader, secrets []string) (json.RawMessage, error) {
	raw, err := readConnectorBody(body)
	if err != nil || !json.Valid(raw) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	for _, secret := range secrets {
		if secret != "" {
			raw = bytes.ReplaceAll(raw, []byte(secret), []byte("[redacted]"))
			quoted, err := json.Marshal(secret)
			if err != nil || bytes.Contains(raw, quoted[1:len(quoted)-1]) {
				return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
			}
		}
	}
	if !json.Valid(raw) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return raw, nil
}

func readConnectorBody(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, connectorResponseLimit+1))
	if err != nil || len(raw) > connectorResponseLimit {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return raw, nil
}
