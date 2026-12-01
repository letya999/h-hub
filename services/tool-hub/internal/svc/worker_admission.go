package svc

import (
	"context"
	"fmt"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/httpapi"
)

func admitWorker(s *Server, req sv1.ClaimWorkerReq, operation string) (sv1.ClaimWorkerReq, error) {
	body, err := req.AdmissionBody(operation)
	if err != nil {
		return req, fmt.Errorf("read worker request: %w", err)
	}
	req.Admission, err = auth.SignWorkerAdmission(s.deps.SelfKey, body, s.deps.Now().Add(2*time.Minute))
	if err != nil {
		return req, fmt.Errorf("sign worker admission: %w", err)
	}
	return req, nil
}

func activateConnectorImage(s *Server, ctx context.Context, req sv1.ClaimWorkerReq) error {
	req, err := admitWorker(s, req, sv1.PinWorkerImageOp)
	if err != nil {
		return err
	}
	tok, err := s.toks.Token(ctx, "spawn-controller")
	if err != nil {
		return fmt.Errorf("connector activation token: %w", err)
	}
	peer := &sv1.Client{T: sv1.HTTP{C: httpapi.NewClientTimeout(s.deps.SpawnURL, tok, 5*time.Minute)}}
	if err := peer.PinWorkerImage(ctx, req); err != nil {
		return fmt.Errorf("install the approved connector image: %w", err)
	}
	return nil
}
