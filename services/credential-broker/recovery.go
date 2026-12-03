package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/services/credential-broker/internal/svc"
)

var checkpointDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func runRecovery(ctx context.Context, server *svc.Server, key ed25519.PrivateKey, args []string) error {
	if len(args) != 3 || !checkpointDigest.MatchString(args[1]) {
		return fmt.Errorf("usage: recovery-export BACKUP-DIGEST CATALOG-PINS | recovery-serve BACKUP-DIGEST RECOVERY-DIRECTORY")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	backup, input := args[1], args[2]
	switch args[0] {
	case "recovery-export":
		pins, err := readRecoveryJSON[[]cv1.RecoveryPin](input)
		if err != nil {
			return err
		}
		proof, err := svc.ExportRecovery(ctx, server, pins, backup, key)
		if err != nil {
			return fmt.Errorf("export source recovery proof: %w", err)
		}
		return printRecovery(proof)
	case "recovery-serve":
		public, ok := key.Public().(ed25519.PublicKey)
		if !ok {
			return fmt.Errorf("invalid recovery signing key")
		}
		return applyRecovery(ctx, server, public, backup, input)
	default:
		return fmt.Errorf("invalid credential broker recovery operation")
	}
}

func applyRecovery(ctx context.Context, server *svc.Server, key ed25519.PublicKey, backup, dir string) error {
	pins, err := readRecoveryJSON[[]cv1.RecoveryPin](filepath.Join(dir, "catalog.json"))
	if err != nil {
		return err
	}
	proof, err := readRecoveryJSON[*svc.RecoveryEvidence](filepath.Join(dir, "evidence.json"))
	if err != nil {
		return err
	}
	report, err := svc.ReconcileRecovery(ctx, server, svc.RestoreRecovery{Backup: backup, Pins: pins, Evidence: proof, Key: key})
	if err != nil {
		return fmt.Errorf("reconcile restored credential bindings: %w", err)
	}
	return printRecovery(report)
}

func readRecoveryJSON[T any](name string) (T, error) {
	var result T
	file, err := os.Open(name)
	if err != nil {
		return result, fmt.Errorf("open recovery metadata: %w", err)
	}
	defer file.Close() //nolint:errcheck // read-only input
	decoder := json.NewDecoder(io.LimitReader(file, 16<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil || decoder.Decode(new(any)) != io.EOF {
		return result, fmt.Errorf("invalid recovery metadata")
	}
	return result, nil
}

func printRecovery[T any](data T) error {
	if err := json.NewEncoder(os.Stdout).Encode(data); err != nil {
		return fmt.Errorf("write recovery result: %w", err)
	}
	return nil
}
