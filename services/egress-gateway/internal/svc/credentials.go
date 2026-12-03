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
	herrors "github.com/letya999/h-hub/shared/errors"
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
}

func withConnectorLease[T any](ctx context.Context, c Credentials, ask cv1.AcquireConnectorReq,
	use func(map[string]string) (T, error)) (T, error) {
	var zero T
	token, err := c.Tokens.Token(ctx, "credential-broker")
	if err != nil {
		return zero, fmt.Errorf("connector broker token: %w", err)
	}
	broker := cv1.Client{T: cv1.HTTP{C: httpapi.NewClientTimeout(c.Broker, token, 10*time.Second)}}
	lease, err := broker.AcquireConnector(ctx, ask)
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

func withCredential[T any](ctx context.Context, creds Credentials, name string, run func(string) (T, error)) (T, error) {
	var zero T
	token, err := creds.Tokens.Token(ctx, "credential-broker")
	if err != nil {
		return zero, fmt.Errorf("broker service token: %w", err)
	}
	peer := cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(creds.Broker, token)}}
	lease, err := peer.Acquire(ctx, cv1.AcquireReq{Ref: "cred://builtin/platform/egress-" + name})
	if err != nil {
		return zero, fmt.Errorf("acquire approved tool credential: %w", err)
	}
	result, callErr := useCredential(lease.Fields["value"], run)
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, revokeErr := peer.Revoke(settle, cv1.RevokeReq{Lease: lease.Lease})
	return result, errors.Join(callErr, revokeErr)
}

func useCredential[T any](value string, run func(string) (T, error)) (T, error) {
	if value == "" {
		var zero T
		return zero, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return run(value)
}
