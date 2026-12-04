package svc

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"software.sslmate.com/src/go-pkcs12"
)

func clientWithConnectorTLS(client *http.Client, profile ev1.ConnectorTLS, fields map[string]string) (*http.Client, error) {
	cert, err := connectorCertificate(profile, fields)
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return connectorTLSClient(client, profile, []tls.Certificate{cert})
}

func connectorTLSClient(client *http.Client, profile ev1.ConnectorTLS, certs []tls.Certificate) (*http.Client, error) {
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.DialTLSContext != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	roots, err := connectorRoots(profile.ServerCA)
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	config := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: certs, RootCAs: roots}
	if profile.RequireHybrid {
		config.CurvePreferences = []tls.CurveID{tls.X25519MLKEM768}
	}
	copy := *client
	copy.Transport = &http.Transport{DialContext: transport.DialContext, TLSHandshakeTimeout: transport.TLSHandshakeTimeout,
		TLSClientConfig: config, DisableKeepAlives: true}
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy, nil
}

func connectorRoots(encoded string) (*x509.CertPool, error) {
	if encoded == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode reviewed server CA: %w", err)
	}
	ca, err := x509.ParseCertificate(raw)
	if err != nil || !ca.IsCA {
		return nil, fmt.Errorf("invalid reviewed server CA")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return roots, nil
}

func connectorCertificate(p ev1.ConnectorTLS, fields map[string]string) (tls.Certificate, error) {
	if p.PKCS12 != "" {
		return decodeConnectorPKCS12(fields[p.PKCS12], fields[p.Password])
	}
	var zero tls.Certificate
	cert, err := base64.StdEncoding.Strict().DecodeString(fields[p.Certificate])
	if err != nil {
		return zero, fmt.Errorf("decode client certificate: %w", err)
	}
	key, err := base64.StdEncoding.Strict().DecodeString(fields[p.PrivateKey])
	defer clear(key)
	if err != nil {
		return zero, fmt.Errorf("decode client key: %w", err)
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return zero, fmt.Errorf("parse client key pair: %w", err)
	}
	return pair, nil
}

func decodeConnectorPKCS12(encoded, password string) (tls.Certificate, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	defer clear(raw)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("decode client bundle: %w", err)
	}
	key, leaf, chain, err := pkcs12.DecodeChain(raw, password)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("open client bundle: %w", err)
	}
	pair := tls.Certificate{PrivateKey: key, Leaf: leaf, Certificate: [][]byte{leaf.Raw}}
	for _, ca := range chain {
		pair.Certificate = append(pair.Certificate, ca.Raw)
	}
	return pair, nil
}
