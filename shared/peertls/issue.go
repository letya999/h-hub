// Package peertls manages the TLS identities on credential service edges.
package peertls

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

func Participates(name string) bool {
	return name == "ingress-gateway" || name == "credential-broker" || name == "tool-hub" || name == "egress-gateway" || name == "channel-hub"
}

func keyFor(source ed25519.PrivateKey, use string) ed25519.PrivateKey {
	mac := hmac.New(sha256.New, source.Seed())
	_, _ = mac.Write([]byte("h-hub mTLS v1/" + use)) // hash.Hash.Write cannot fail.
	return ed25519.NewKeyFromSeed(mac.Sum(nil))
}

func Issue(dir, service string, authority, identity ed25519.PrivateKey, now time.Time) error {
	caKey := keyFor(authority, "issuer")
	peerKey := keyFor(identity, "service/"+service)
	defer clear(caKey)
	defer clear(peerKey)
	ca, err := issueAuthority(caKey)
	if err != nil {
		return err
	}
	leaf, err := issuePeer(service, ca, caKey, peerKey, now)
	if err != nil {
		return err
	}
	key, err := x509.MarshalPKCS8PrivateKey(peerKey)
	if err != nil {
		return fmt.Errorf("encode peer private key: %w", err)
	}
	defer clear(key)
	return writeTLSFiles(dir, ca.Raw, leaf, key)
}

func issueAuthority(key ed25519.PrivateKey) (*x509.Certificate, error) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "h-hub peer CA"},
		NotBefore: start, NotAfter: start.AddDate(20, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, key.Public(), key)
	if err != nil {
		return nil, fmt.Errorf("issue installation CA: %w", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("read installation CA: %w", err)
	}
	return parsed, nil
}

func issuePeer(name string, ca *x509.Certificate, caKey, peerKey ed25519.PrivateKey, now time.Time) ([]byte, error) {
	serial := make([]byte, 16)
	if _, err := rand.Read(serial); err != nil {
		return nil, fmt.Errorf("generate peer serial: %w", err)
	}
	serial[0] |= 1
	leaf := &x509.Certificate{SerialNumber: new(big.Int).SetBytes(serial), DNSNames: []string{name},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 0, 90), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, peerKey.Public(), caKey)
	if err != nil {
		return nil, fmt.Errorf("issue peer identity: %w", err)
	}
	return der, nil
}

func writeTLSFiles(dir string, ca, cert, key []byte) error {
	dir = filepath.Join(dir, "tls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create peer identity directory: %w", err)
	}
	for _, file := range []struct {
		name, kind string
		raw        []byte
	}{
		{"ca.pem", "CERTIFICATE", ca}, {"peer.pem", "CERTIFICATE", cert}, {"peer.key", "PRIVATE KEY", key},
	} {
		body := pem.EncodeToMemory(&pem.Block{Type: file.kind, Bytes: file.raw})
		err := os.WriteFile(filepath.Join(dir, file.name), body, 0o600)
		clear(body)
		if err != nil {
			return fmt.Errorf("write peer identity %s: %w", file.name, err)
		}
	}
	return nil
}
