package v1

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"time"

	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type DispatchSigner struct {
	Key ed25519.PrivateKey
	Now func() time.Time
}

type dispatchFrame struct {
	Operation   string
	Idempotency string
	Request     any
}

const dispatchPurpose = "tool-egress-dispatch"

func (s DispatchSigner) sign(frame dispatchFrame) (string, error) {
	if s.Now == nil || frame.Idempotency == "" {
		return "", herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return "", fmt.Errorf("encode egress dispatch: %w", err)
	}
	proof, err := auth.SignBoundRequest(s.Key, dispatchPurpose, raw, s.Now().Add(30*time.Second))
	if err != nil {
		return "", fmt.Errorf("sign egress dispatch: %w", err)
	}
	return proof, nil
}

func verifyDispatch(key ed25519.PublicKey, now time.Time, proof string, frame dispatchFrame) error {
	raw, err := json.Marshal(frame)
	if err != nil || frame.Idempotency == "" || auth.VerifyBoundRequest(key, dispatchPurpose, proof, raw, now) != nil {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return nil
}

func (r RemoteReq) VerifyDispatch(key ed25519.PublicKey, now time.Time, call string) error {
	proof := r.DispatchProof
	r.DispatchProof = ""
	return verifyDispatch(key, now, proof, dispatchFrame{RemoteMCPOp, call, r})
}

func (r ConnectorReadReq) VerifyDispatch(key ed25519.PublicKey, now time.Time, call string) error {
	proof := r.DispatchProof
	r.DispatchProof = ""
	return verifyDispatch(key, now, proof, dispatchFrame{ConnectorReadOp, call, r})
}
