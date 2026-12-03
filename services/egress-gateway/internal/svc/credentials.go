package svc

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/shared/httpapi"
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
}

func withConnectorLease[T any](ctx context.Context, c Credentials, ask cv1.AcquireConnectorReq,
	use func(map[string]string) (T, error)) (T, error) {
	return withBrokerLease(ctx, c, func(broker cv1.Client) (cv1.AcquireResp, error) {
		return broker.AcquireConnector(ctx, ask)
	}, use)
}

func withBrokerLease[T any](ctx context.Context, c Credentials, acquire func(cv1.Client) (cv1.AcquireResp, error),
	use func(map[string]string) (T, error)) (T, error) {
	var zero T
	token, err := c.Tokens.Token(ctx, "credential-broker")
	if err != nil {
		return zero, fmt.Errorf("connector broker token: %w", err)
	}
	broker := cv1.Client{T: cv1.HTTP{C: httpapi.NewClientTimeout(c.Broker, token, 10*time.Second)}}
	lease, err := acquire(broker)
	if err != nil {
		return zero, fmt.Errorf("connector credential lease: %w", err)
	}
	result, callErr := use(lease.Fields)
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, revokeErr := broker.Revoke(settle, cv1.RevokeReq{Lease: lease.Lease})
	return result, errors.Join(callErr, revokeErr)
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
