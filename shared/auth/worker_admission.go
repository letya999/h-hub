package auth

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const workerAdmission = "worker-admission"

type requestBinding struct {
	Hash      [32]byte `json:"hash"`
	ExpiresAt int64    `json:"expires_at"`
}

// SignWorkerAdmission binds an approved worker request to its exact body.
func SignWorkerAdmission(key ed25519.PrivateKey, body []byte, expires time.Time) (string, error) {
	return SignBoundRequest(key, workerAdmission, body, expires)
}

// SignBoundRequest binds a service decision to a request body and purpose.
func SignBoundRequest(key ed25519.PrivateKey, purpose string, body []byte, expires time.Time) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	raw, err := json.Marshal(requestBinding{Hash: sha256.Sum256(body), ExpiresAt: expires.Unix()})
	if err != nil {
		return "", fmt.Errorf("encode request binding: %w", err)
	}
	return Sign(key, purpose, raw)
}

// VerifyWorkerAdmission rejects a changed or expired worker request.
func VerifyWorkerAdmission(key ed25519.PublicKey, raw string, body []byte, now time.Time) error {
	return VerifyBoundRequest(key, workerAdmission, raw, body, now)
}

// VerifyBoundRequest rejects a changed, expired or differently purposed request.
func VerifyBoundRequest(key ed25519.PublicKey, purpose, raw string, body []byte, now time.Time) error {
	token, err := Parse(raw)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if token.Purpose != purpose || token.Verify(key) != nil {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	var binding requestBinding
	if err := json.Unmarshal(token.Payload, &binding); err != nil ||
		binding.ExpiresAt <= now.Unix() || binding.Hash != sha256.Sum256(body) {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return nil
}
