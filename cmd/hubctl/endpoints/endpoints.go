// Package endpoints loads the operator endpoint table materialized by init.
package endpoints

import (
	"fmt"
	"os"
	"strings"

	"github.com/letya999/h-hub/shared/endpoints"
)

const tablePath = "/etc/hhub/endpoints"

// URL resolves one deployed service endpoint. Missing or malformed
// topology data is a refusal; hubctl owns no default address.
func URL(service string) (string, error) {
	data, err := os.ReadFile(tablePath)
	if err != nil {
		return "", fmt.Errorf("read endpoint table: %w", err)
	}
	t, err := endpoints.Parse(strings.TrimSpace(string(data)))
	if err != nil {
		return "", fmt.Errorf("endpoint table: %w", err)
	}
	if t[service] == "" {
		return "", fmt.Errorf("endpoint table has no %s", service)
	}
	return t[service], nil
}

// Override resolves an optional explicit flag value against the
// materialized endpoint table.
func Override(flagValue, service string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	u, err := URL(service)
	if err != nil {
		return "", fmt.Errorf("%s endpoint: %w", service, err)
	}
	return u, nil
}
