package svc

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	"github.com/letya999/h-hub/services/spawn-controller/internal/worker"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/store"
)

func workerHandlers(s *Server) sv1.WorkerHandlers {
	return sv1.WorkerHandlers{
		Claim: func(ctx context.Context, r sv1.ClaimWorkerReq) (sv1.ClaimWorkerResp, error) {
			return claimWorker(s, ctx, r)
		},
		Lease: func(ctx context.Context, r sv1.WorkerLeaseReq) (sv1.WorkerLeaseResp, error) {
			return changeWorkerLease(s.workers, ctx, r)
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
	if err := verifyWorkerAdmission(s.deps.ToolKey, s.deps.Now, req, sv1.ClaimWorkerOp); err != nil {
		return sv1.ClaimWorkerResp{}, err
	}
	if req.Owner == "" || req.Space == "" || req.Digest == "" || req.Key == "" {
		return sv1.ClaimWorkerResp{}, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	profile, spec, err := claimProfile(s.deps.WorkerPolicy, req)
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
	return claimedWorkerAwake(s, ctx, w, profile.WorkerCredentialPin())
}

func reserveClaim(s *Server, ctx context.Context, req sv1.ClaimWorkerReq, claim worker.Claim) (worker.Record, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (worker.Record, error) { //nolint:wrapcheck // transaction labels database failures
		if err := workerSpace(ctx, tx, req); err != nil {
			return worker.Record{}, err
		}
		var err error
		if req.Launch != nil {
			claim.Image, err = installedWorkerImage(ctx, tx, claim.Image)
			if err != nil {
				return worker.Record{}, err
			}
		}
		return s.workers.Reserve(ctx, tx, claim)
	})
}

func claimProfile(policy wv1.Policy, req sv1.ClaimWorkerReq) (wv1.Profile, string, error) {
	if req.Launch == nil {
		profile, ok := policy.Profiles[req.Profile]
		if !ok {
			return wv1.Profile{}, "", herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("profile", req.Profile) //nolint:wrapcheck // shared error form
		}
		return profile, "", nil
	}
	if !connectorScope.MatchString(req.Scope) || req.Skill != nil || req.Launch.OCI == nil {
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

func claimedWorkerAwake(s *Server, ctx context.Context, w worker.Record, pin string) (sv1.ClaimWorkerResp, error) {
	out := sv1.ClaimWorkerResp{Worker: w.ID, Generation: w.Generation, Lease: w.Lease, Ready: w.Ready()}
	if !out.Ready {
		return out, nil
	}
	ref := backend.WorkerRef{Key: w.ID, Generation: w.Generation}
	if err := s.deps.Docker.Freezer().ResumeWorker(ctx, ref); err != nil {
		return sv1.ClaimWorkerResp{}, fmt.Errorf("wake frozen worker: %w", err)
	}
	out.SocketSlot, out.Token = w.Slot, workerToken(s.deps.SelfKey, w.Generation)
	if pin == "" {
		return out, nil
	}
	return attestWorkerRecipient(ctx, s, w, out, pin)
}

func attestWorkerRecipient(ctx context.Context, s *Server, w worker.Record, out sv1.ClaimWorkerResp, pin string) (sv1.ClaimWorkerResp, error) {
	var health struct{ Public []byte }
	client := wv1.NewHTTPClient(wv1.SocketPath(w.Slot), out.Token, time.Second)
	if err := client.Do(ctx, http.MethodGet, wv1.HealthPath, nil, &health); err != nil {
		return out, fmt.Errorf("read cellinit public key: %w", err)
	}
	r := cv1.WorkerRecipient{Owner: w.Owner, Space: w.Space, Scope: w.Scope, Launch: pin, Call: w.Lease, Public: health.Public}
	body, err := json.Marshal(r)
	if err != nil {
		return out, fmt.Errorf("encode attested worker: %w", err)
	}
	out.Recipient = &r
	out.Proof, err = auth.SignBoundRequest(s.deps.SelfKey, cv1.WorkerRecipientPurpose, body, s.deps.Now().Add(time.Minute))
	if err != nil {
		return out, fmt.Errorf("sign worker attestation: %w", err)
	}
	return out, nil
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

func verifyWorkerAdmission(key ed25519.PublicKey, now func() time.Time, req sv1.ClaimWorkerReq, operation string) error {
	body, err := req.AdmissionBody(operation)
	if err != nil {
		return fmt.Errorf("read admission body: %w", err)
	}
	if err := auth.VerifyWorkerAdmission(key, req.Admission, body, now()); err != nil {
		return fmt.Errorf("verify worker admission: %w", err)
	}
	return nil
}

func changeWorkerLease(workers *worker.Registry, ctx context.Context, req sv1.WorkerLeaseReq) (sv1.WorkerLeaseResp, error) {
	if err := workerCaller(ctx); err != nil {
		return sv1.WorkerLeaseResp{}, err
	}
	l := worker.Lease{Owner: req.Owner, Space: req.Space, Worker: req.Worker, Generation: req.Generation, ID: req.Lease}
	if err := workers.ChangeLease(ctx, l, req.Action); err != nil {
		return sv1.WorkerLeaseResp{}, fmt.Errorf("worker lease: %w", err)
	}
	return sv1.WorkerLeaseResp{OK: true}, nil
}
