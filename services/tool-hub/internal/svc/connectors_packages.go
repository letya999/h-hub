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
	"github.com/letya999/h-hub/shared/fsm"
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
		r, err := recordRecipeDraft(ctx, tx, recipeDraftInput{recipe: draft, now: s.deps.Now()})
		return thv1.RecipeImportResp{Recipe: r.recipe}, err
	})
}

func reserveReviewedBuild(ctx context.Context, s *Server, a ownerreq.ApprovedAction, review *thv1.ConnectorReview,
	build func(wv1.PackageLock) (string, error)) (connectorRow, error) {
	attempt, err := startConnectorAttempt(ctx, s, a, review.Recipe.ContentDigest())
	if err != nil {
		return connectorRow{}, err
	}
	if attempt.stage == "failed" {
		return connectorRow{}, ownerreq.ErrAwaitingExternalInput
	}
	if attempt.stage == "expired" || attempt.stage == "cancelled" {
		return connectorRow{}, herrors.ErrStale
	}
	a.Deadline = attempt.expires
	conn, err := reviewedSlot(ctx, s, a, *review)
	if err != nil {
		return conn, err
	}
	if err := reserveAttemptSlot(ctx, s, &attempt, conn.id); err != nil {
		return conn, err
	}
	conn.attempt = attempt
	err = resolveAttemptBuild(ctx, s, &conn, &review.Recipe, build)
	if err != nil && a.LastClaim && conn.attempt.stage == "building" {
		err = pauseFailedAttempt(ctx, s, &conn.attempt)
	}
	return conn, err
}

func resolveAttemptBuild(ctx context.Context, s *Server, conn *connectorRow, recipe *thv1.Recipe, build func(wv1.PackageLock) (string, error)) error {
	a := &conn.attempt
	if a.stage == "slot-reserved" {
		if err := stepConnectorAttempt(ctx, s, a, attemptStep{event: "build", next: "building"}); err != nil {
			return err
		}
	}
	changed, err := thv1.ResolveReviewedBuild(recipe, conn.draft, func(lock wv1.PackageLock) (string, error) {
		if a.stage != "building" {
			return "", herrors.ErrStale
		}
		return build(lock)
	})
	if err != nil {
		return fmt.Errorf("resolve attempted connector build: %w", err)
	}
	if a.stage != "building" {
		return nil
	}
	step := attemptStep{event: "built", next: "built"}
	if changed {
		step.save = builtConnectorDraft(conn, recipe)
	}
	return stepConnectorAttempt(ctx, s, a, step)
}

func builtConnectorDraft(conn *connectorRow, recipe *thv1.Recipe) fsm.Hook {
	return func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		err := tx.QueryRowContext(ctx, `UPDATE connectors SET draft=jsonb_set(jsonb_set(draft,'{packaging,image}',to_jsonb($1::text)),
			'{digest}',to_jsonb($2::text)) WHERE id=$3 AND request_id=$4 AND draft=$5
			AND EXISTS (SELECT 1 FROM connector_slots WHERE connector=$3) RETURNING draft`,
			recipe.Packaging.Image, recipe.Digest, conn.id, conn.request, conn.draft).Scan(&conn.draft)
		if errors.Is(err, sql.ErrNoRows) {
			return herrors.ErrStale
		}
		if err != nil {
			return fmt.Errorf("publish attempted connector build: %w", err)
		}
		return nil
	}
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
