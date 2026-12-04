package svc

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/peertls"
)

type Credentials struct {
	Tokens     *idv1.ServiceTokens
	Broker     string
	Private    PrivateMCP
	Local      LocalMCP
	Catalog    ev1.CatalogSources
	Reviewer   ed25519.PublicKey
	PrivateSSH map[string]bool
	WebSearch  ev1.WebSearchProvider
	Peer       *peertls.Identity
	FormHost   string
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
	var observeErr error
	if lease.Decision != "" {
		observeErr = broker.ObserveConnectorUse(settle, cv1.ConnectorOutcomeReq{
			Decision: lease.Decision, Result: connectorUseResult(result, callErr, verify)})
	}
	_, revokeErr := broker.Revoke(settle, cv1.RevokeReq{Lease: lease.Lease})
	return result, errors.Join(callErr, observeErr, revokeErr)
}

func connectorUseResult[T any](result T, err error, verify bool) string {
	if err != nil {
		return connectorUseFailure(err)
	}
	switch out := any(result).(type) {
	case ev1.ConnectorReadResp:
		if verify || out.Verification != "" {
			return recordedVerification(out.Verification)
		}
		return observedConnectorResult(out.Status >= 200 && out.Status < 300)
	case ev1.RemoteResp:
		if verify || out.Verification != "" {
			return recordedVerification(out.Verification)
		}
	case ev1.SSHResult:
		return observedConnectorResult(out.ExitCode == 0)
	}
	return cv1.ConnectorSucceeded
}

func connectorUseFailure(err error) string {
	switch herrors.CodeOf(err) {
	case herrors.CodeForbidden:
		return cv1.ConnectorRejected
	case herrors.CodeUnavailable:
		return cv1.ConnectorUnavailable
	case herrors.CodeInvalid:
		return cv1.ConnectorReviewRequired
	default:
		return cv1.ConnectorUncertain
	}
}

func recordedVerification(result string) string {
	if result == "confirmed" {
		return cv1.ConnectorSucceeded
	}
	if result != cv1.ConnectorSucceeded && cv1.ValidConnectorOutcome(result) {
		return result
	}
	return cv1.ConnectorReviewRequired
}

func observedConnectorResult(ok bool) string {
	if ok {
		return cv1.ConnectorSucceeded
	}
	return cv1.ConnectorRejected
}

func ReviewedPrivateSSH(addresses []string) (map[string]bool, error) {
	peers := make(map[string]bool, len(addresses))
	for _, address := range addresses {
		host, port, err := net.SplitHostPort(address)
		if err != nil || host == "" || port == "" || peers[address] {
			return nil, fmt.Errorf("invalid private SSH endpoint")
		}
		peers[address] = true
	}
	return peers, nil
}
