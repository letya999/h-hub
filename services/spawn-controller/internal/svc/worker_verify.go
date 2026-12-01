package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// verifyWorkerAbsence is the owning service's zero check for one worker key.
func verifyWorkerAbsence(s *Server, ctx context.Context, r sv1.VerifyWorkerReq) (sv1.VerifyWorkerResp, error) {
	var out sv1.VerifyWorkerResp
	if err := workerCaller(ctx); err != nil {
		return out, err
	}
	if r.Owner == "" || r.Space == "" || (r.Worker == "") == (r.Scope == "") {
		return out, herrors.New(herrors.CodeInvalid, "err.missing-input")
	}
	if r.Scope != "" {
		return verifyConnectorScope(s, ctx, r)
	}
	resp, err := workerMachineAbsence(s, ctx, r)
	if err != nil || !resp.Absent {
		return resp, err
	}
	return workerContainerAbsence(s, ctx, r.Worker)
}

func workerMachineAbsence(s *Server, ctx context.Context, r sv1.VerifyWorkerReq) (sv1.VerifyWorkerResp, error) {
	w, err := s.workers.Lookup(ctx, r.Worker)
	if errors.Is(err, sql.ErrNoRows) {
		return sv1.VerifyWorkerResp{Absent: true}, nil
	}
	if err != nil {
		return sv1.VerifyWorkerResp{}, fmt.Errorf("lookup worker absence: %w", err)
	}
	if !auth.CanAct(auth.Scope{Owner: r.Owner, Space: r.Space}, auth.Scope{Owner: w.Owner, Space: w.Space}) {
		return sv1.VerifyWorkerResp{}, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if w.State != "absent" {
		return sv1.VerifyWorkerResp{Detail: "machine " + w.State}, nil
	}
	return sv1.VerifyWorkerResp{Absent: true}, nil
}

func workerContainerAbsence(s *Server, ctx context.Context, key string) (sv1.VerifyWorkerResp, error) {
	workers, err := s.deps.Docker.Workers(ctx)
	if err != nil {
		return sv1.VerifyWorkerResp{}, fmt.Errorf("inspect worker absence: %w", err)
	}
	for _, item := range workers {
		if item.Key == key {
			return sv1.VerifyWorkerResp{Detail: "container " + item.Generation}, nil
		}
	}
	return sv1.VerifyWorkerResp{Absent: true}, nil
}
