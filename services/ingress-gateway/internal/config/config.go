package config

import (
	"fmt"
	"os"

	"github.com/letya999/h-hub/shared/endpoints"
)

type C struct {
	Sub, Keys, Identity, Broker string
	FormOrigin                  string
}

func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), Keys: os.Getenv("HHUB_KEYS")}
	if c.Sub != "ingress-gateway" || c.Keys == "" {
		return c, fmt.Errorf("ingress identity and keys are required")
	}
	peers, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"), "identity-hub", "credential-broker")
	if err != nil {
		return c, fmt.Errorf("ingress endpoints: %w", err)
	}
	c.Identity, c.Broker = peers["identity-hub"], peers["credential-broker"]
	c.FormOrigin = os.Getenv("HHUB_FORM_ORIGIN")
	return c, nil
}
