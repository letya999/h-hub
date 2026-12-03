package v1

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

const catalogReviewPurpose = "catalog-access-review"

// DeclaredAccess supplies review facts missing from a published OCI catalog entry.
type DeclaredAccess struct {
	Source, Image, Pin   string
	Tools, Args, Aliases []string
	PeerEnv              string `json:"peer_env" yaml:"peer_env"`
	Access               ConnectorAccess
	Revision             uint
}

func ParseDeclaredAccess(raw []byte) ([]DeclaredAccess, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var declared []DeclaredAccess
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&declared); err != nil || len(declared) > 64 {
		return nil, fmt.Errorf("invalid connector access file")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("connector access file must have a single document")
	}
	return declared, nil
}

func (r CatalogReq) reviewBytes() ([]byte, error) {
	r.ReviewSeal = ""
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("encode catalog review: %w", err)
	}
	return raw, nil
}

func (r *CatalogReq) SignReview(key ed25519.PrivateKey, now time.Time) error {
	if len(r.Reviewed) == 0 {
		return nil
	}
	body, err := r.reviewBytes()
	if err != nil {
		return err
	}
	r.ReviewSeal, err = auth.SignBoundRequest(key, catalogReviewPurpose, body, now.Add(30*time.Second))
	if err != nil {
		return fmt.Errorf("sign reviewed catalog access: %w", err)
	}
	return nil
}

func (r CatalogReq) VerifyReview(key ed25519.PublicKey, now time.Time) error {
	if len(r.Reviewed) == 0 && r.ReviewSeal == "" {
		return nil
	}
	body, err := r.reviewBytes()
	if err != nil || len(r.Reviewed) > 64 || auth.VerifyBoundRequest(key, catalogReviewPurpose, r.ReviewSeal, body, now) != nil {
		return herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return nil
}
