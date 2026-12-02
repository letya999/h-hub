package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func workerHandlers(s *Server) sv1.WorkerHandlers {
	return sv1.WorkerHandlers{
		Claim: func(ctx context.Context, r sv1.ClaimWorkerReq) (sv1.ClaimWorkerResp, error) {
			return claimWorker(s, ctx, r)
		},
		Lease: func(ctx context.Context, r sv1.WorkerLeaseReq) (sv1.WorkerLeaseResp, error) {
			return changeWorkerLease(s, ctx, r)
		},
		Verify: func(ctx context.Context, r sv1.VerifyWorkerReq) (sv1.VerifyWorkerResp, error) {
			return verifyWorkerAbsence(s, ctx, r)
		},
		Pin: func(ctx context.Context, r sv1.ClaimWorkerReq) (struct{}, error) {
			return struct{}{}, pinWorkerImage(s, ctx, r)
		},
		Build: func(ctx context.Context, r wv1.PackageLock) (sv1.PackageImage, error) {
			return buildReviewedPackage(ctx, s, r)
		},
	}
}

func workerCaller(ctx context.Context) error {
	if !auth.CanAct(httpapi.CallerScope(ctx), auth.Scope{Purpose: "service", Subject: "tool-hub"}) {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return nil
}

func claimWorker(s *Server, ctx context.Context, req sv1.ClaimWorkerReq) (sv1.ClaimWorkerResp, error) {
	if err := workerCaller(ctx); err != nil {
		return sv1.ClaimWorkerResp{}, err
	}
	if err := verifyWorkerAdmission(s, req, sv1.ClaimWorkerOp); err != nil {
		return sv1.ClaimWorkerResp{}, err
	}
	if req.Owner == "" || req.Space == "" || req.Digest == "" || req.Key == "" {
		return sv1.ClaimWorkerResp{}, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	profile, spec, err := claimProfile(s, req)
	if err != nil {
		return sv1.ClaimWorkerResp{}, err
	}
	scope, err := workerScope(req, profile)
	if err != nil {
		return sv1.ClaimWorkerResp{}, err
	}
	claim := worker.Claim{
		Key:   worker.Key{Owner: req.Owner, Space: req.Space, Profile: req.Profile, Digest: req.Digest, Scope: scope},
		Image: profile.Image, Lease: req.Key, Spec: spec,
	}
	w, err := reserveClaim(s, ctx, req, claim)
	if err != nil {
		return sv1.ClaimWorkerResp{}, err
	}
	return claimedWorkerAwake(s, ctx, w, sv1.ClaimWorkerResp{})
}

func reserveClaim(s *Server, ctx context.Context, req sv1.ClaimWorkerReq, claim worker.Claim) (worker.Record, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return worker.Record{}, fmt.Errorf("begin worker claim: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // best-effort close
	if err := workerSpace(ctx, tx, req); err != nil {
		return worker.Record{}, err
	}
	if req.Launch != nil {
		claim.Image, err = installedWorkerImage(ctx, tx, claim.Image)
		if err != nil {
			return worker.Record{}, err
		}
	}
	w, err := s.workers.Reserve(ctx, tx, claim)
	if err != nil {
		return worker.Record{}, fmt.Errorf("reserve worker: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return worker.Record{}, fmt.Errorf("commit worker claim: %w", err)
	}
	return w, nil
}

func claimProfile(s *Server, req sv1.ClaimWorkerReq) (wv1.Profile, string, error) {
	if req.Launch == nil {
		profile, ok := s.deps.WorkerPolicy.Profiles[req.Profile]
		if !ok {
			return wv1.Profile{}, "", herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("profile", req.Profile) //nolint:wrapcheck // shared error form
		}
		return profile, "", nil
	}
	if req.Scope == "" || !connectorScope.MatchString(req.Scope) || req.Skill != nil || req.Launch.OCI == nil {
		return wv1.Profile{}, "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if err := req.Launch.Validate(); err != nil {
		return wv1.Profile{}, "", herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	raw, err := json.Marshal(req.Launch)
	if err != nil {
		return wv1.Profile{}, "", fmt.Errorf("worker profile encode: %w", err)
	}
	return *req.Launch, string(raw), nil
}

var connectorScope = regexp.MustCompile(`^connector/[a-z0-9-]{8,80}$`)

func workerScope(req sv1.ClaimWorkerReq, profile wv1.Profile) (string, error) {
	if req.Launch != nil {
		return req.Scope, nil
	}
	if profile.OCI == nil {
		return skillWorkerKey(req)
	}
	if req.Skill != nil {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if profile.OCI.Executor == "cli" {
		return "cli/" + req.Key, nil
	}
	return "", nil
}

func claimedWorkerAwake(s *Server, ctx context.Context, w worker.Record, out sv1.ClaimWorkerResp) (sv1.ClaimWorkerResp, error) {
	if err := wakeClaimedWorker(s, ctx, w); err != nil {
		return out, err
	}
	return claimedWorker(s, w), nil
}

// wakeClaimedWorker resumes a frozen worker so its sessions answer
// on the first terminal call after a freeze.
func wakeClaimedWorker(s *Server, ctx context.Context, w worker.Record) error {
	if !w.Ready() {
		return nil
	}
	ref := backend.WorkerRef{Key: w.ID, Generation: w.Generation}
	if err := s.deps.Docker.Freezer().ResumeWorker(ctx, ref); err != nil {
		return fmt.Errorf("wake frozen worker: %w", err)
	}
	return nil
}

func claimedWorker(s *Server, w worker.Record) sv1.ClaimWorkerResp {
	out := sv1.ClaimWorkerResp{Worker: w.ID, Generation: w.Generation, Lease: w.Lease, Ready: w.Ready()}
	if out.Ready {
		out.SocketSlot, out.Token = w.Slot, workerToken(s.deps.SelfKey, w.Generation)
	}
	return out
}

func workerSpace(ctx context.Context, tx *sql.Tx, req sv1.ClaimWorkerReq) error {
	sp, err := ownedSpaceForUpdate(ctx, tx, req.Owner, req.Space)
	if err != nil {
		return err
	}
	if staleDigest(req.Digest, sp.digest) {
		return herrors.ErrStale
	}
	if req.Launch != nil {
		return requireOpenWorkerScope(ctx, tx, req.Space, req.Scope)
	}
	return nil
}

func verifyWorkerAdmission(s *Server, req sv1.ClaimWorkerReq, operation string) error {
	body, err := req.AdmissionBody(operation)
	if err != nil {
		return fmt.Errorf("read admission body: %w", err)
	}
	if err := auth.VerifyWorkerAdmission(s.deps.ToolKey, req.Admission, body, s.deps.Now()); err != nil {
		return fmt.Errorf("verify worker admission: %w", err)
	}
	return nil
}

func changeWorkerLease(s *Server, ctx context.Context, req sv1.WorkerLeaseReq) (sv1.WorkerLeaseResp, error) {
	if err := workerCaller(ctx); err != nil {
		return sv1.WorkerLeaseResp{}, err
	}
	l := worker.Lease{Owner: req.Owner, Space: req.Space, Worker: req.Worker, Generation: req.Generation, ID: req.Lease}
	if err := s.workers.ChangeLease(ctx, l, req.Action); err != nil {
		return sv1.WorkerLeaseResp{}, fmt.Errorf("worker lease: %w", err)
	}
	return sv1.WorkerLeaseResp{OK: true}, nil
}
