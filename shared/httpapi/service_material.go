package httpapi

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"

	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/edges"
)

type ServiceMaterial struct {
	Key              ed25519.PrivateKey
	Issuer, Operator ed25519.PublicKey
	Edges            edges.Table
}

func LoadServiceMaterial(dir, service string) (ServiceMaterial, error) {
	var out ServiceMaterial
	var err error
	out.Key, err = auth.LoadPrivateKey(filepath.Join(dir, "service.key"))
	if err != nil {
		return out, fmt.Errorf("service key: %w", err)
	}
	out.Issuer, err = auth.LoadPublicKey(filepath.Join(dir, "pubs", "identity-hub.pub"))
	if err != nil {
		return out, fmt.Errorf("issuer key: %w", err)
	}
	out.Operator, err = auth.LoadPublicKey(filepath.Join(dir, "pubs", "operator.pub"))
	if err != nil {
		return out, fmt.Errorf("operator key: %w", err)
	}
	edgeData, err := os.ReadFile(filepath.Join(dir, "edges"))
	if err != nil {
		return out, fmt.Errorf("edges: %w", err)
	}
	tab, err := edges.Parse(string(edgeData))
	if err != nil {
		return out, fmt.Errorf("edge table: %w", err)
	}
	out.Edges = tab.For(service)
	return out, nil
}
