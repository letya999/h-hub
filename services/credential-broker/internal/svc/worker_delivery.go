package svc

import (
	"context"
	"encoding/json"
	"fmt"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func sealWorkerCredential(s connectorFormOps, ctx context.Context, r cv1.WorkerCredentialReq) (cv1.WorkerCredential, error) {
	if err := verifyWorkerRecipient(s, ctx, r); err != nil {
		return cv1.WorkerCredential{}, err
	}
	lease, err := acquireConnectorLease(s, ctx, r.AcquireConnectorReq, &r.Recipient)
	return cv1.WorkerCredential{Envelope: lease.envelope, Decision: lease.Decision}, err
}

func verifyWorkerRecipient(s connectorFormOps, ctx context.Context, r cv1.WorkerCredentialReq) error {
	rec := r.Recipient
	if !auth.CanAct(httpapi.CallerScope(ctx), auth.Scope{Purpose: "service", Subject: "tool-hub"}) || r.Verify || rec.Owner != r.Binding.Owner || rec.Space != r.Binding.Space ||
		rec.Scope != "connector/"+r.Binding.Pin.Connector || rec.Launch == "" || rec.Call == "" {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode worker recipient: %w", err)
	}
	if err := auth.VerifyBoundRequest(s.deps.WorkerAttestor, cv1.WorkerRecipientPurpose, r.Proof, body, s.deps.Now()); err != nil {
		return fmt.Errorf("verify worker attestation: %w", err)
	}
	return nil
}
