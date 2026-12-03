// Package config reads credential-broker's declared env (rule 14).
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/letya999/h-hub/services/credential-broker/internal/keyring"
	"github.com/letya999/h-hub/shared/endpoints"
)

type Cfg struct {
	Sub     string // HHUB_SUB
	Keys    string // HHUB_KEYS: service keys, pubs and edges
	DBPath  string // HHUB_DB_PATH: the SQLCipher file inside the volume
	DBKey   string // HHUB_DB_KEY: path to the hex database key (outside volumes)
	KEKPath string // HHUB_KEK_PATH: envelope KEK path (outside volumes)
	Peers   endpoints.Table
}

// AcquireRefs loads the reference policy materialized from the descriptor.
func AcquireRefs(keys string) (map[string]map[string]bool, error) {
	raw, err := os.ReadFile(filepath.Join(keys, "credential-refs.json"))
	if err != nil {
		return nil, fmt.Errorf("read credential references: %w", err)
	}
	var out map[string]map[string]bool
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse credential references: %w", err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("credential reference policy is empty")
	}
	return out, nil
}

func ConnectorSources(keys string) (keyring.Configuration, error) {
	var out keyring.Configuration
	raw, err := os.ReadFile(filepath.Join(keys, "connector-sources.json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("read connector source registry: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil || decoder.Decode(new(any)) != io.EOF {
		return out, fmt.Errorf("invalid connector source registry")
	}
	return out, nil
}

func Env() (Cfg, error) {
	var c Cfg
	missing := ""
	for _, e := range []struct {
		name string
		dst  *string
	}{
		{"HHUB_SUB", &c.Sub}, {"HHUB_KEYS", &c.Keys},
		{"HHUB_DB_PATH", &c.DBPath}, {"HHUB_DB_KEY", &c.DBKey},
		{"HHUB_KEK_PATH", &c.KEKPath},
	} {
		*e.dst = os.Getenv(e.name)
		if *e.dst == "" && missing == "" {
			missing = e.name
		}
	}
	if missing != "" {
		return c, fmt.Errorf("config: missing %s", missing)
	}
	peers, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"), "identity-hub", "egress-gateway", "spawn-controller", "tool-hub")
	if err != nil {
		return c, fmt.Errorf("credential broker service endpoints: %w", err)
	}
	c.Peers = peers
	return c, nil
}
