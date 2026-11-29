//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/letya999/h-hub/cmd/cellinit/internal/cellinit"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

func bootstrap(ctx context.Context, operation string, in io.Reader) error {
	if operation == "install-skill-credentials" {
		if err := cellinit.InstallSkillCredentials(in); err != nil {
			return fmt.Errorf("stage skill delivery: %w", err)
		}
		return nil
	}
	if operation == "install-cli-credential" {
		if err := cellinit.InstallCLI(in); err != nil {
			return fmt.Errorf("install CLI delivery: %w", err)
		}
		return nil
	}
	if operation == "install-hardening" {
		raw, err := io.ReadAll(io.LimitReader(in, 64<<10))
		if err != nil {
			return fmt.Errorf("read hardening policy: %w", err)
		}
		if err := cellinit.StageHardening(raw); err != nil {
			return fmt.Errorf("stage hardening policy: %w", err)
		}
		return nil
	}
	token, err := readToken(in)
	if err != nil {
		return err
	}
	switch operation {
	case "install-token":
		return stageToken(token)
	case "probe":
		return probe(ctx, token)
	}
	return errors.New("unknown cellinit operation")
}

func probe(ctx context.Context, token string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	client := wv1.NewHTTPClient(wv1.WorkerSocket, token, 200*time.Millisecond)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := client.Do(ctx, http.MethodGet, wv1.HealthPath, nil, nil)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("cellinit readiness: %w", err)
		case <-ticker.C:
		}
	}
}

// seedToolchainCaches links the read-only image toolchain cache into the
// writable /cache tmpfs so cargo can lock and write metadata in CARGO_HOME
// while reading crate sources through the image-warmed registry.
func seedToolchainCaches() {
	src := "/usr/local/cargo/registry"
	dst := "/cache/cargo/registry"
	if _, err := os.Stat(src); err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return
	}
	if err := os.Symlink(src, dst); err != nil {
		return
	}
}
