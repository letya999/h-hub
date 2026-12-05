package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

// useConnectorPeer delivers the connector credential lease through the
// worker slot credential file before the first use. The lease values never
// enter the worker profile, the spawn-controller intent rows or any log:
// tool-hub writes them through the host side of the slot volume it already
// owns, and cellinit maps them onto exactly the environment names the
// reviewed recipe declared when the connector process starts. The file is
// removed with the activation and the lease is settled or revoked.
func useConnectorPeer(ctx context.Context, s *Server, conn connectorRow, in connectorWorkerCall, use func() error) error {
	access := in.recipe.Access()
	if access == nil {
		return use()
	}
	profile := in.recipe.WorkerProfile()
	if profile.OCI == nil {
		return use()
	}
	names := wv1.PeerBinding{Credential: profile.OCI.PeerEnv}.Credentials()
	if len(names) == 0 {
		return use()
	}
	release, err := deliverConnectorEnvironment(ctx, s, conn, in, names)
	if err != nil {
		s.l.Error(ctx, "connector credential delivery", err)
		return use()
	}
	defer release()
	return use()
}

// deliverConnectorEnvironment acquires the lease and writes the slot file.
// It returns the cleanup that revokes the lease and removes the file. The
// delivery is strictly one environment variable to one credential field:
// the application axis maps a single secret, and wider mappings wait for
// the mechanism bounded by issue #50.
func deliverConnectorEnvironment(ctx context.Context, s *Server, conn connectorRow, in connectorWorkerCall, names []string) (func(), error) {
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return nil, err
	}
	lease, err := broker.AcquireConnector(ctx, cv1.AcquireConnectorReq{
		Binding: thv1.ConnectorOperationBinding(in.recipe, connectorBinding(conn), in.actual), Destination: in.recipe.Access().Origin, Operation: "GET"})
	if err != nil {
		return nil, fmt.Errorf("connector credential lease: %w", err)
	}
	if len(names) != 1 || len(lease.Fields) != 1 {
		return nil, revokeConnectorLease(ctx, broker, lease, errors.New("connector environment mapping is not one-to-one"))
	}
	var value string
	for _, field := range lease.Fields {
		value = field
	}
	raw, err := json.Marshal(map[string]string{names[0]: value})
	if err != nil {
		return nil, revokeConnectorLease(ctx, broker, lease, fmt.Errorf("encode connector environment: %w", err))
	}
	file := wv1.CredentialEnvFile(wv1.SocketPath(in.worker.SocketSlot))
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		return nil, revokeConnectorLease(ctx, broker, lease, fmt.Errorf("write connector environment: %w", err))
	}
	return func() { releaseConnectorEnvironment(ctx, s, broker, lease, file) }, nil
}

// releaseConnectorEnvironment removes the slot file and settles or revokes
// the lease with a fresh deadline, since the activation context is done.
func releaseConnectorEnvironment(ctx context.Context, s *Server, broker cv1.Client, lease cv1.AcquireResp, file string) {
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.l.Error(settle, "connector environment cleanup", err)
	}
	if lease.Decision != "" {
		if err := settleConnectorEnvironment(settle, broker, lease.Decision); err != nil {
			s.l.Error(settle, "connector environment settle", err)
		}
		return
	}
	if _, err := broker.Revoke(settle, cv1.RevokeReq{Lease: lease.Lease}); err != nil {
		s.l.Error(settle, "connector environment revoke", err)
	}
}

func revokeConnectorLease(ctx context.Context, broker cv1.Client, lease cv1.AcquireResp, cause error) error {
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if lease.Lease != "" {
		if _, err := broker.Revoke(settle, cv1.RevokeReq{Lease: lease.Lease}); err != nil {
			return errors.Join(cause, fmt.Errorf("revoke connector lease: %w", err))
		}
	}
	return cause
}

func settleConnectorEnvironment(ctx context.Context, broker cv1.Client, decision string) error {
	return broker.SettleConnectorUse(ctx, cv1.ConnectorOutcomeReq{Decision: decision, Result: cv1.ConnectorUncertain}) //nolint:wrapcheck // the caller logs the settle failure
}
