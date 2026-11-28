// Package config reads the model gateway's declared environment.
package config

import (
	"fmt"
	"os"

	"github.com/letya999/h-hub/shared/endpoints"
)

type C struct{ Sub, DSN, Keys, IdentityURL, SpawnURL, BrokerURL string }

func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), DSN: os.Getenv("HHUB_DSN"), Keys: os.Getenv("HHUB_KEYS")}
	for _, v := range []string{c.Sub, c.DSN, c.Keys} {
		if v == "" {
			return c, fmt.Errorf("model config: HHUB_SUB, HHUB_DSN and HHUB_KEYS required")
		}
	}
	t, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"), "identity-hub", "spawn-controller", "credential-broker")
	if err != nil {
		return c, fmt.Errorf("model endpoints: %w", err)
	}
	c.IdentityURL, c.SpawnURL, c.BrokerURL = t["identity-hub"], t["spawn-controller"], t["credential-broker"]
	return c, nil
}
