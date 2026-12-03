// Package config is the single place this service reads its declared
// environment (rule 14).
package config

import (
	"fmt"
	"os"

	"github.com/letya999/h-hub/shared/endpoints"
)

// C is the service configuration: the declared env list.
type C struct {
	Sub         string // HHUB_SUB
	DSN         string // HHUB_DSN
	Keys        string // HHUB_KEYS: service.key, pubs/, edges
	IdentityURL string
	SpawnURL    string
	ChannelURL  string
	ToolURL     string
	MemoryURL   string
}

// Env loads C from the environment; every declared variable is
// required (missing input is a refusal).
func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), DSN: os.Getenv("HHUB_DSN"), Keys: os.Getenv("HHUB_KEYS")}
	for _, v := range []string{c.Sub, c.DSN, c.Keys} {
		if v == "" {
			return c, fmt.Errorf("config: HHUB_SUB, HHUB_DSN and HHUB_KEYS are required")
		}
	}
	t, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"),
		"identity-hub", "spawn-controller", "channel-hub", "tool-hub", "memory-hub")
	if err != nil {
		return c, fmt.Errorf("task endpoints: %w", err)
	}
	c.IdentityURL, c.SpawnURL = t["identity-hub"], t["spawn-controller"]
	c.ChannelURL, c.ToolURL = t["channel-hub"], t["tool-hub"]
	c.MemoryURL = t["memory-hub"]
	return c, nil
}
