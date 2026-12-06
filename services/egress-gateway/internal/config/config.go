// Package config reads egress-gateway's declared environment.
package config

import (
	"fmt"
	"os"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/endpoints"
)

type C struct {
	Sub, Keys, Identity, Broker, PrivateMCP, LocalMCP string
	CatalogSources                                    ev1.CatalogSources
	WebSearch                                         ev1.WebSearchProvider
	PrivateSSH                                        []string
	PrivateConnect                                    []string
	FormHost                                          string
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
	cfg.PrivateSSH = strings.Fields(os.Getenv("HHUB_EGRESS_PRIVATE_SSH"))
	cfg.PrivateConnect = strings.Fields(os.Getenv("HHUB_EGRESS_PRIVATE_CONNECT"))
	if raw := os.Getenv("HHUB_FORM_ORIGIN"); raw != "" {
		origin, parseErr := cv1.ParseFormOrigin(raw)
		if parseErr != nil {
			return cfg, fmt.Errorf("credential form origin: %w", parseErr)
		}
		cfg.FormHost = cv1.FormHostname(origin)
	}
	err = loadProviders(&cfg)
	return cfg, err
}

func loadProviders(cfg *C) error {
	var err error
	cfg.CatalogSources, err = ev1.ParseCatalogSources(os.Getenv("HHUB_CATALOG_SOURCES"))
	if err != nil {
		return fmt.Errorf("configure catalog sources: %w", err)
	}
	cfg.WebSearch, err = ev1.ParseWebSearchProvider(os.Getenv("HHUB_EGRESS_WEB_SEARCH"))
	if err != nil {
		return fmt.Errorf("configure web search: %w", err)
	}
	return nil
}
