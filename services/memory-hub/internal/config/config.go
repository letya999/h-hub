// Package config reads memory-hub's declared environment.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/letya999/h-hub/shared/endpoints"
)

type C struct{ Sub, DSN, Keys, Vault, ModelURL, IdentityURL, SpawnURL, ToolURL string }

func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), DSN: os.Getenv("HHUB_DSN"), Keys: os.Getenv("HHUB_KEYS"), Vault: os.Getenv("HHUB_MEMORY_VAULT")}
	if c.Sub != "memory-hub" || c.DSN == "" || c.Keys == "" || !validVault(c.Vault) {
		return c, fmt.Errorf("memory-hub requires HHUB_SUB, HHUB_DSN, HHUB_KEYS and an absolute HHUB_MEMORY_VAULT")
	}
	table, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"), "model-gateway", "identity-hub", "spawn-controller", "tool-hub")
	if err != nil {
		return c, fmt.Errorf("memory endpoints: %w", err)
	}
	c.ModelURL = table["model-gateway"]
	c.IdentityURL, c.SpawnURL, c.ToolURL = table["identity-hub"], table["spawn-controller"], table["tool-hub"]
	return c, nil
}

func validVault(path string) bool {
	return filepath.IsAbs(path) && path != "/" && filepath.Clean(path) == path
}
