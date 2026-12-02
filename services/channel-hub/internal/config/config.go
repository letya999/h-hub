// Package config reads the channel service's declared environment.
package config

import (
	"fmt"
	"os"

	"github.com/letya999/h-hub/shared/endpoints"
)

type C struct {
	Sub, DSN, Keys, IdentityURL, TaskURL, SpawnURL, ModelURL, BrokerURL, ToolURL string
	FormOrigin                                                                   string
}

func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), DSN: os.Getenv("HHUB_DSN"), Keys: os.Getenv("HHUB_KEYS")}
	for _, v := range []string{c.Sub, c.DSN, c.Keys} {
		if v == "" {
			return c, fmt.Errorf("channel config: HHUB_SUB, HHUB_DSN and HHUB_KEYS required")
		}
	}
	t, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"),
		"identity-hub", "task-engine", "spawn-controller", "model-gateway", "credential-broker", "tool-hub")
	if err != nil {
		return c, fmt.Errorf("channel endpoints: %w", err)
	}
	c.IdentityURL, c.TaskURL, c.SpawnURL = t["identity-hub"], t["task-engine"], t["spawn-controller"]
	c.ModelURL, c.BrokerURL, c.ToolURL = t["model-gateway"], t["credential-broker"], t["tool-hub"]
	c.FormOrigin = os.Getenv("HHUB_FORM_ORIGIN")
	return c, nil
}
