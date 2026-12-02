package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// pinWorkerImage installs an immutable image after tool-hub records an approval.
func pinWorkerImage(s *Server, ctx context.Context, req sv1.ClaimWorkerReq) error {
	if err := workerCaller(ctx); err != nil {
		return err
	}
	if err := verifyWorkerAdmission(s, req, sv1.PinWorkerImageOp); err != nil {
		return err
	}
	if req.Launch == nil {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	profile, _, err := claimProfile(s, req)
	if err != nil {
		return err
	}
	sp, err := getSpace(ctx, s.db, req.Owner, req.Space)
	if err != nil {
		return err
	}
	if staleDigest(req.Digest, sp.digest) {
		return herrors.ErrStale
	}
	if wv1.BuiltPackage(profile.Image) {
		_, err := installedWorkerImage(ctx, s.db, profile.Image)
		return err
	}
	id, err := s.deps.Docker.ActivateOCI(ctx, profile.Image)
	if err != nil {
		return fmt.Errorf("pin approved worker image: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO image_pins(reference,image_id) VALUES($1,$2)
		ON CONFLICT(reference) DO NOTHING`, profile.Image, id); err != nil {
		return fmt.Errorf("record installed worker image: %w", err)
	}
	recorded, err := installedWorkerImage(ctx, s.db, profile.Image)
	if err != nil {
		return err
	}
	if recorded != id {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	return nil
}

type imagePinReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func installedWorkerImage(ctx context.Context, db imagePinReader, ref string) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, "SELECT image_id FROM image_pins WHERE reference=$1", ref).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if err != nil {
		return "", fmt.Errorf("read installed worker image: %w", err)
	}
	return id, nil
}
