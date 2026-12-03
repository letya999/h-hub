package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
)

func deliverCLI(s *Server, ctx context.Context, w worker.Record, recipe *wv1.OCI) (retErr error) {
	if recipe == nil || recipe.Executor != "cli" || recipe.Credential == "" {
		return nil
	}
	if err := verifyWorkerDigest(s, ctx, w); err != nil {
		return err
	}
	client, err := workerBrokerClient(s, ctx)
	if err != nil {
		return err
	}
	lease, err := client.Acquire(ctx, cv1.AcquireReq{Ref: recipe.Credential})
	if err != nil {
		return fmt.Errorf("acquire reviewed CLI credential: %w", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_, err := client.Revoke(closeCtx, cv1.RevokeReq{Lease: lease.Lease})
		retErr = errors.Join(retErr, err)
	}()
	secret := lease.Fields["value"]
	if secret == "" {
		return errors.New("CLI credential value is missing")
	}
	raw, err := json.Marshal(wv1.CLICredential{Call: w.Lease, ExpiresAt: lease.ExpiresAt, Value: secret})
	if err != nil {
		return fmt.Errorf("encode CLI credential: %w", err)
	}
	if err := backend.InstallCLI(s.deps.Docker, ctx, backend.WorkerRef{Key: w.ID, Generation: w.Generation}, string(raw)); err != nil {
		return fmt.Errorf("deliver one-call credential: %w", err)
	}
	return nil
}
