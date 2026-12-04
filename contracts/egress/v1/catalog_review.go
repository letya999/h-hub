package v1

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

const catalogReviewPurpose = "catalog-access-review"

// DeclaredAccess supplies review facts missing from a published OCI catalog entry.
type DeclaredAccess struct {
	Source, Image, Pin   string
	Tools, Args, Aliases []string
	Environment          []string `json:"environment,omitempty" yaml:"environment,omitempty"`
	PeerEnv              string   `json:"peer_env" yaml:"peer_env"`
	Access               ConnectorAccess
	Revision             uint
	OAuth                *cv1.OAuthProfile `json:",omitempty"`
	GitBuild             *wv1.PackageLock  `json:",omitempty" yaml:"git_build,omitempty"`
}

func (d DeclaredAccess) ValidRemote() bool {
	return d.Source != "" && d.Source == d.Access.RemoteEndpoint && d.Access.Valid() && d.Image == "" && d.Pin == "" &&
		d.PeerEnv == "" && d.GitBuild == nil && len(d.Tools)+len(d.Aliases)+len(d.Args)+len(d.Environment) == 0 && d.Revision == 0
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

func MergeDeclaredAccess(files ...[]byte) ([]DeclaredAccess, error) {
	var merged []DeclaredAccess
	for _, raw := range files {
		entries, err := ParseDeclaredAccess(raw)
		if err != nil {
			return nil, err
		}
		merged = append(merged, entries...)
	}
	if len(merged) > 64 {
		return nil, fmt.Errorf("too many declared connector access entries")
	}
	return merged, nil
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
