package main

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/peertls"
)

func distributeTLS(conf, dst, name string) error {
	issuer, err := auth.LoadPrivateKey(filepath.Join(conf, "keys", "operator.key"))
	if err != nil {
		return fmt.Errorf("load installation authority: %w", err)
	}
	defer clear(issuer)
	key, err := auth.LoadPrivateKey(filepath.Join(dst, "service.key"))
	if err != nil {
		return fmt.Errorf("load peer identity input: %w", err)
	}
	defer clear(key)
	if err := peertls.Issue(dst, name, issuer, key, time.Now()); err != nil {
		return fmt.Errorf("provision TLS for %s: %w", name, err)
	}
	return nil
}
