// Package config reads egress-gateway's declared environment.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/endpoints"
)

type C struct {
	Sub, Keys, Identity, Broker, PrivateMCP, LocalMCP string
	ConnectorRecipes                                  []byte
	CatalogSources                                    ev1.CatalogSources
}

func Env() (C, error) {
	cfg := C{Sub: os.Getenv("HHUB_SUB"), Keys: os.Getenv("HHUB_KEYS")}
	if cfg.Sub != "egress-gateway" || cfg.Keys == "" {
		return cfg, fmt.Errorf("egress configuration requires HHUB_SUB and HHUB_KEYS")
	}
	peers, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"), "identity-hub", "credential-broker")
	if err != nil {
		return cfg, fmt.Errorf("tool egress endpoints: %w", err)
	}
	cfg.Identity, cfg.Broker = peers["identity-hub"], peers["credential-broker"]
	cfg.PrivateMCP = os.Getenv("HHUB_EGRESS_PRIVATE_MCP")
	cfg.LocalMCP = os.Getenv("HHUB_EGRESS_LOCAL_MCP")
	cfg.CatalogSources, err = ev1.ParseCatalogSources(os.Getenv("HHUB_CATALOG_SOURCES"))
	if err != nil {
		return cfg, fmt.Errorf("configure catalog sources: %w", err)
	}
	cfg.ConnectorRecipes, err = readConnectorRecipes("/run/hhub-connector-config/access.yaml")
	return cfg, err
}

func readConnectorRecipes(path string) ([]byte, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open connector access configuration: %w", err)
	}
	defer file.Close() //nolint:errcheck // read-only configuration
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read connector access configuration: %w", err)
	}
	if len(raw) > limit {
		return nil, fmt.Errorf("connector access configuration exceeds %d bytes", limit)
	}
	return raw, nil
}
