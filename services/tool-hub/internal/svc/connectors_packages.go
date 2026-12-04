package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/store"
)

func importPackageRecipe(ctx context.Context, s *Server, ref thv1.RecipeRef, p thv1.PackageRecipe) (thv1.RecipeImportResp, error) {
	draft, err := p.Draft(ref.Name, ref.Version)
	if err != nil {
		return thv1.RecipeImportResp{}, fmt.Errorf("draft package recipe: %w", err)
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (thv1.RecipeImportResp, error) { //nolint:wrapcheck // keep recipe refusal codes
		key := draft.Ref()
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
			return thv1.RecipeImportResp{}, fmt.Errorf("serialize package recipe: %w", err)
		}
		current, err := loadRecipe(ctx, s.db, key)
		if err == nil {
			draft.Packaging.Image = current.Packaging.Image
			if current.ContentDigest() != draft.ContentDigest() {
				return thv1.RecipeImportResp{}, herrors.ErrStale
			}
			return thv1.RecipeImportResp{Recipe: current}, nil
		}
		if herrors.CodeOf(err) != herrors.CodeNotFound {
			return thv1.RecipeImportResp{}, err
		}
		image, err := buildConnectorPackage(ctx, s, p.Lock)
		if err != nil {
			return thv1.RecipeImportResp{}, fmt.Errorf("build recipe package: %w", err)
		}
		draft.Packaging.Image = image
		draft.Digest = draft.ContentDigest()
		err = putRecipe(ctx, tx, &draft)
		return thv1.RecipeImportResp{Recipe: draft}, err
	})
}

func reserveReviewedBuild(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review *thv1.ConnectorReview,
	build func(wv1.PackageLock) (string, error)) (connectorRow, error) {
	conn, err := reviewedSlot(ctx, s, a, *review)
	if err != nil || conn.state != "pending" {
		return conn, err
	}
	changed, err := thv1.ResolveReviewedBuild(&review.Recipe, conn.draft, build)
	if err != nil || !changed {
		return conn, err //nolint:wrapcheck // the build contract labels failures
	}
	err = s.db.QueryRowContext(ctx, `UPDATE connectors
		SET draft=jsonb_set(jsonb_set(draft,'{packaging,image}',to_jsonb($1::text)),'{digest}',to_jsonb($2::text))
		WHERE id=$3 AND request_id=$4 AND draft=$5 AND EXISTS (SELECT 1 FROM fsm.machines
			WHERE kind='connector' AND id=$3 AND state='pending' AND deadline_at>$6 FOR UPDATE) RETURNING draft`,
		review.Recipe.Packaging.Image, review.Recipe.Digest, conn.id, conn.request, conn.draft, s.deps.Now()).Scan(&conn.draft)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return conn, herrors.ErrStale
	case err != nil:
		return conn, fmt.Errorf("pin built connector draft: %w", err)
	}
	return conn, nil
}

func buildConnectorPackage(ctx context.Context, s *Server, lock wv1.PackageLock) (string, error) {
	token, err := s.toks.Token(ctx, "spawn-controller")
	if err != nil {
		return "", fmt.Errorf("package build token: %w", err)
	}
	client := &sv1.Client{T: sv1.HTTP{C: httpapi.NewClientTimeout(s.deps.SpawnURL, token, 3*time.Minute)}}
	pin, err := sv1.BuildPackage(ctx, client, lock)
	if err != nil {
		return "", fmt.Errorf("build approved connector package: %w", err)
	}
	return pin.Image, nil
}
