package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"github.com/letya999/h-hub/shared/auth"
)

const payloadName = "backup.age"
const proofName = "backup.sig"
const signingContext = "h-hub recovery bundle v1\x00"

func sealBundle(source, bundle, recipientPath, signerPath string) error {
	recipientText, err := os.ReadFile(recipientPath)
	if err != nil {
		return fmt.Errorf("read recovery recipient: %w", err)
	}
	recipient, err := age.ParseX25519Recipient(strings.TrimSpace(string(recipientText)))
	if err != nil {
		return fmt.Errorf("parse recovery recipient: %w", err)
	}
	key, err := auth.LoadPrivateKey(signerPath)
	if err != nil {
		return fmt.Errorf("read backup signing key: %w", err)
	}
	digest, err := encryptBundle(source, bundle, recipient)
	if err != nil {
		return err
	}
	return writeNew(filepath.Join(bundle, proofName), ed25519.Sign(key, append([]byte(signingContext), digest...)))
}

func encryptBundle(source, bundle string, recipient age.Recipient) ([]byte, error) {
	dst, err := createNew(filepath.Join(bundle, payloadName))
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	ciphertext, err := age.Encrypt(io.MultiWriter(dst, hash), recipient)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("encrypt backup: %w", err), dst.Close())
	}
	err = errors.Join(packArchive(source, ciphertext), ciphertext.Close(), dst.Sync(), dst.Close())
	return hash.Sum(nil), err
}

func openBundle(bundle, target, identityPath, verifierPath string) error {
	key, err := auth.LoadPublicKey(verifierPath)
	if err != nil {
		return fmt.Errorf("read trusted backup verifier: %w", err)
	}
	proof, err := os.ReadFile(filepath.Join(bundle, proofName))
	if err != nil {
		return fmt.Errorf("read backup signature: %w", err)
	}
	digest, err := decryptBundle(bundle, target, identityPath)
	if err != nil {
		return err
	}
	if !ed25519.Verify(key, append([]byte(signingContext), digest...), proof) {
		return fmt.Errorf("backup signature does not match the installation")
	}
	return nil
}

func decryptBundle(bundle, target, identityPath string) ([]byte, error) {
	identityText, err := os.ReadFile(identityPath)
	if err != nil {
		return nil, fmt.Errorf("read recovery identity: %w", err)
	}
	defer clear(identityText)
	identity, err := age.ParseX25519Identity(strings.TrimSpace(string(identityText)))
	if err != nil {
		return nil, fmt.Errorf("parse recovery identity: %w", err)
	}
	file, err := os.Open(filepath.Join(bundle, payloadName))
	if err != nil {
		return nil, fmt.Errorf("open encrypted backup: %w", err)
	}
	hash := sha256.New()
	reader, err := age.Decrypt(io.TeeReader(file, hash), identity)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("decrypt backup: %w", err), file.Close())
	}
	err = errors.Join(unpackArchive(target, reader), file.Close())
	return hash.Sum(nil), err
}

func createNew(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create recovery file: %w", err)
	}
	return f, nil
}

func writeNew(path string, body []byte) error {
	f, err := createNew(path)
	if err != nil {
		return err
	}
	_, err = f.Write(body)
	return errors.Join(err, f.Sync(), f.Close())
}
