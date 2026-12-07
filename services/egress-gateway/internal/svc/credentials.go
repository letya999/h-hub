package svc

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/peertls"
)

type Credentials struct {
	Tokens       *idv1.ServiceTokens
	Broker       string
	Private      PrivateMCP
	Local        LocalMCP
	Catalog      ev1.CatalogSources
	Reviewer     ed25519.PublicKey
	PrivatePeers map[string]bool
	ProxyLeases  *ProxyLeases
	WebSearch    ev1.WebSearchProvider
	Peer         *peertls.Identity
	FormHost     string
}

func (c Credentials) ownFormHost(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && c.FormHost != "" && cv1.FormHostname(u) == c.FormHost
}

func withConnectorLease[T any](ctx context.Context, c Credentials, ask cv1.AcquireConnectorReq,
	use func(map[string]string) (T, error)) (T, error) {
	return withBrokerLease(ctx, c, ask.Verify, func(broker cv1.Client) (cv1.AcquireResp, error) {
		return broker.AcquireConnector(ctx, ask)
	}, use)
}

func withBrokerLease[T any](ctx context.Context, c Credentials, verify bool, acquire func(cv1.Client) (cv1.AcquireResp, error),
	use func(map[string]string) (T, error)) (T, error) {
	var zero T
	token, err := c.Tokens.Token(ctx, "credential-broker")
	if err != nil {
		return zero, fmt.Errorf("connector broker token: %w", err)
	}
	wire := httpapi.NewClientTimeout(c.Broker, token, 10*time.Second)
	if c.Peer != nil {
		wire = c.Peer.Client(c.Broker, "credential-broker", token, 10*time.Second)
	}
	broker := cv1.Client{T: cv1.HTTP{C: wire}}
	lease, err := acquire(broker)
	if err != nil {
		return zero, fmt.Errorf("connector credential lease: %w", err)
	}
	result, callErr := use(lease.Fields)
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if lease.Decision != "" {
		err := broker.SettleConnectorUse(settle, cv1.ConnectorOutcomeReq{
			Decision: lease.Decision, Result: connectorUseResult(result, callErr, verify)})
		return result, errors.Join(callErr, err)
	}
	_, revokeErr := broker.Revoke(settle, cv1.RevokeReq{Lease: lease.Lease})
	return result, errors.Join(callErr, revokeErr)
}

func connectorUseResult[T any](result T, err error, verify bool) cv1.ConnectorOutcome {
	if err != nil {
		return ev1.CredentialOperationFailure(err)
	}
	var verification cv1.ConnectorOutcome
	succeeded := true
	switch out := any(result).(type) {
	case ev1.ConnectorReadResp:
		verification, succeeded = out.Verification, out.Status >= 200 && out.Status < 300
	case ev1.RemoteResp:
		verification = out.Verification
	case ev1.SSHResult:
		verification, succeeded = out.Verification, out.ExitCode == 0
	}
	if verify {
		return ev1.CredentialVerification(verification, nil)
	}
	if succeeded {
		return cv1.ConnectorSucceeded
	}
	return cv1.ConnectorRejected
}

func commandVerification(result ev1.SSHResult, err error, verify bool) (ev1.SSHResult, error) {
	if err == nil && verify {
		result.Verification = cv1.ConnectorRejected
		if result.ExitCode == 0 {
			result.Verification = cv1.ConnectorConfirmed
		}
		result.Stdout, result.Stderr = "", ""
	}
	return result, err
}

func ReviewedPrivatePeers(addresses []string) (map[string]bool, error) {
	peers := make(map[string]bool, len(addresses))
	for _, entry := range addresses {
		protocol, address, _ := strings.Cut(entry, "=")
		host, port, err := net.SplitHostPort(address)
		number, portErr := strconv.ParseUint(port, 10, 16)
		if !slices.Contains([]string{"ssh", "connect"}, protocol) || err != nil || host == "" ||
			portErr != nil || number == 0 || strconv.FormatUint(number, 10) != port || peers[entry] {
			return nil, fmt.Errorf("invalid private endpoint")
		}
		peers[entry] = true
	}
	return peers, nil
}
