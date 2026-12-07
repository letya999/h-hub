package main

import (
	"archive/tar"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptedBackupAuthenticatesAndRestoresMembers(t *testing.T) {
	t.Parallel()
	source, output, keys := t.TempDir(), t.TempDir(), t.TempDir()
	signer, verifier := recoveryFixtureKeys(t)
	if err := keygen(keys); err != nil {
		t.Fatal(err)
	}
	secret := []byte(rand.Text())
	if err := writeNew(filepath.Join(source, "broker-db-key"), secret); err != nil {
		t.Fatal(err)
	}
	if err := sealBundle(source, output, filepath.Join(keys, "recipient"), signer); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(output, payloadName)
	raw, err := os.ReadFile(payload)
	if err != nil || bytes.Contains(raw, secret) {
		t.Fatal("the backup has no encrypted payload or contains the raw fixture")
	}
	identity := filepath.Join(keys, "identity")
	restored := t.TempDir()
	if err := openBundle(output, restored, identity, verifier); err != nil {
		t.Fatal(err)
	}
	material, err := os.ReadFile(filepath.Join(restored, "broker-db-key"))
	if err != nil || !bytes.Equal(secret, material) {
		t.Fatal("backup did not recover the original member")
	}
	assertRecoveryRejectsSubstitution(t, output, identity, verifier, raw)
}

func assertRecoveryRejectsSubstitution(t *testing.T, bundle, identity, verifier string, ciphertext []byte) {
	t.Helper()
	other := t.TempDir()
	if err := keygen(other); err != nil {
		t.Fatal(err)
	}
	if err := openBundle(bundle, t.TempDir(), filepath.Join(other, "identity"), verifier); err == nil {
		t.Fatal("backup accepted a different recovery identity")
	}
	_, untrusted := recoveryFixtureKeys(t)
	if err := openBundle(bundle, t.TempDir(), identity, untrusted); err == nil {
		t.Fatal("backup accepted an untrusted signer")
	}
	if err := os.WriteFile(filepath.Join(bundle, payloadName), ciphertext[:len(ciphertext)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := openBundle(bundle, t.TempDir(), identity, verifier); err == nil {
		t.Fatal("backup accepted incomplete ciphertext")
	}
}

func TestRecoveryArchiveRejectsAnUnconfinedPath(t *testing.T) {
	t.Parallel()
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	if err := writer.WriteHeader(&tar.Header{Name: "../outside", Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unpackArchive(t.TempDir(), &archive); err == nil {
		t.Fatal("recovery extracted an escaping path")
	}
}

func recoveryFixtureKeys(t *testing.T) (string, string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	signer, verifier := filepath.Join(dir, "signer"), filepath.Join(dir, "verifier")
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	writeFixturePEM(t, signer, "PRIVATE KEY", der)
	der, err = x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	writeFixturePEM(t, verifier, "PUBLIC KEY", der)
	return signer, verifier
}

func writeFixturePEM(t *testing.T, path, kind string, der []byte) {
	t.Helper()
	if err := writeNew(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})); err != nil {
		t.Fatal(err)
	}
}
