package svc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/letya999/h-hub/services/credential-broker/internal/keyring"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const sqlCipher = "sqlcipher"
const externalManaged = "external-managed"

type connectorSource interface {
	Check(context.Context) error
	read(context.Context, connectorVersion) ([]byte, error)
}

type managedConnectorSource interface {
	connectorSource
	WriteManaged(context.Context, string, []byte) error
	DeleteManaged(context.Context, string) error
}

type sqlCipherSource struct{}

func (sqlCipherSource) Check(context.Context) error { return nil }

func (sqlCipherSource) read(_ context.Context, version connectorVersion) ([]byte, error) {
	if len(version.material) == 0 {
		return nil, keyring.ErrMissing
	}
	return version.material, nil
}

type secretServiceSource struct{ keyring.SecretService }

func (source secretServiceSource) read(ctx context.Context, version connectorVersion) ([]byte, error) {
	raw, err := source.Resolve(ctx, version.item, version.mode != externalManaged)
	if err != nil {
		return nil, fmt.Errorf("read selected credential source: %w", err)
	}
	return raw, nil
}

type ConnectorSources struct {
	keyringWrites sync.Mutex
	managed       string
	sources       map[string]secretServiceSource
	external      map[string]keyring.ExternalItem
}

func NewConnectorSources(cfg keyring.Configuration) (*ConnectorSources, error) {
	out := &ConnectorSources{managed: cmp.Or(cfg.Managed, sqlCipher), sources: map[string]secretServiceSource{}, external: cfg.External}
	for name, socket := range cfg.SecretService {
		bus, err := keyring.NewSecretService(socket)
		if err != nil || !keyring.ValidItemID(name) || name == sqlCipher {
			return nil, fmt.Errorf("invalid connector Secret Service registration")
		}
		out.sources[name] = secretServiceSource{bus}
	}
	if _, err := out.backend(out.managed); err != nil {
		return nil, fmt.Errorf("invalid default connector source: %w", err)
	}
	if err := out.validateExternal(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *ConnectorSources) validateExternal() error {
	seen := map[[2]string]bool{}
	for alias, item := range s.external {
		key := [2]string{item.Source, item.Item}
		_, registered := s.sources[item.Source]
		if !keyring.ValidItemID(alias) || !keyring.ValidItemID(item.Item) || !registered || seen[key] {
			return fmt.Errorf("invalid or duplicate external credential item registration")
		}
		if item.Owner == "" || item.Space == "" || item.Provider == "" || item.Purpose == "" {
			return fmt.Errorf("external credential item requires a complete account scope")
		}
		seen[key] = true
	}
	return nil
}

func (s *ConnectorSources) backend(name string) (connectorSource, error) {
	if name == sqlCipher {
		return sqlCipherSource{}, nil
	}
	if s != nil {
		if source, ok := s.sources[name]; ok {
			return source, nil
		}
	}
	return nil, unavailableSource(keyring.ErrUnavailable)
}

func (s *ConnectorSources) managedName() string {
	if s == nil {
		return sqlCipher
	}
	return s.managed
}

func (s *ConnectorSources) externalItem(f connectorForm, alias string) (keyring.ExternalItem, error) {
	if s != nil {
		i, ok := s.external[alias]
		if ok && i.Owner == f.binding.Owner && i.Space == f.binding.Space && i.Provider == f.plan.Provider && i.Purpose == f.plan.Purpose {
			return i, nil
		}
	}
	return keyring.ExternalItem{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
}

func unavailableSource(err error) error {
	code, status := herrors.CodeUnavailable, "unavailable"
	switch {
	case errors.Is(err, keyring.ErrLocked):
		status = "locked"
	case errors.Is(err, keyring.ErrMissing):
		code, status = herrors.CodeNotFound, "missing"
	}
	failure := herrors.New(code, "err.credential-source-"+status)
	failure.Details = map[string]any{"source_status": status}
	return failure
}
