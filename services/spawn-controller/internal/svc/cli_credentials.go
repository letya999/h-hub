package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func deliverCLI(s *Server, ctx context.Context, w worker.Record, recipe *wv1.OCI) (retErr error) {
	space, err := getSpace(ctx, s.db, w.Owner, w.Space)
	if err != nil {
		return err
	}
	doc, err := specPassports(space)
	if err != nil {
		return err
	}
	if staleDigest(w.Digest, space.digest) {
		return herrors.ErrStale
	}
	if err := authorizeWorkerRecipe(doc, w.Profile, recipe, w.SpecRaw != ""); err != nil {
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

func authorizeOCI(doc Passports, profile string, recipe *wv1.OCI) error {
	if slices.Contains(doc.Tools.Names(), profile) && doc.Tools.Executor(profile) == recipe.Executor {
		for _, capability := range recipe.Tools {
			if slices.Contains(doc.Grants.Allow, capability) {
				return nil
			}
		}
	}
	return herrors.New(herrors.CodeForbidden, "err.tool-denied")
}

// authorizeConnectorOCI admits a dynamic connector profile through the connectors toolset selection.
func authorizeConnectorOCI(doc Passports, recipe *wv1.OCI) error {
	if !slices.Contains(doc.Tools.Names(), "connectors") || doc.Tools.Executor("connectors") != "toolhub" {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	for _, capability := range recipe.Tools {
		if slices.Contains(doc.Grants.Allow, capability) {
			return nil
		}
	}
	return herrors.New(herrors.CodeForbidden, "err.tool-denied")
}
