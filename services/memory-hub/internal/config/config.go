// Package config reads memory-hub's declared environment.
package config

import (
	"fmt"
	"os"
	"path/filepath"
)

type C struct{ Sub, DSN, Keys, Vault string }

func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), DSN: os.Getenv("HHUB_DSN"), Keys: os.Getenv("HHUB_KEYS"), Vault: os.Getenv("HHUB_MEMORY_VAULT")}
	if c.Sub != "memory-hub" || c.DSN == "" || c.Keys == "" || !validVault(c.Vault) {
		return c, fmt.Errorf("memory-hub requires HHUB_SUB, HHUB_DSN, HHUB_KEYS and an absolute HHUB_MEMORY_VAULT")
	}
	return c, nil
}

func validVault(path string) bool {
	return filepath.IsAbs(path) && path != "/" && filepath.Clean(path) == path
}
