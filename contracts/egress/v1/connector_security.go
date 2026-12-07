package v1

import (
	"crypto/x509"
	"encoding/base64"
	"slices"
)

// ConnectorTLS selects a reviewed TLS 1.3 client credential and trust policy.
type ConnectorTLS struct {
	Certificate   string `json:"certificate,omitempty"`
	PrivateKey    string `json:"private_key,omitempty" yaml:"private_key,omitempty"`
	PKCS12        string `json:"pkcs12,omitempty"`
	Password      string `json:"password,omitempty"`
	ServerCA      string `json:"server_ca,omitempty" yaml:"server_ca,omitempty"`
	RequireHybrid bool   `json:"require_hybrid,omitempty" yaml:"require_hybrid,omitempty"`
}

// ConnectorSignature is the RFC 9421 Ed25519 request profile.
type ConnectorSignature struct {
	Key   string `json:"key"`
	KeyID string `json:"key_id" yaml:"key_id"`
}

func (a ConnectorApplication) securityFields() ([]string, bool) {
	var fields []string
	if p := a.MTLS; p != nil {
		if !p.Valid() {
			return nil, false
		}
		fields = append(fields, p.BinaryFields()...)
		if p.Password != "" {
			fields = append(fields, p.Password)
		}
	}
	if p := a.Signature; p != nil {
		if !connectorQueryKey.MatchString(p.KeyID) || p.Key == "" || a.overridesSignature() {
			return nil, false
		}
		fields = append(fields, p.Key)
	}
	slices.Sort(fields)
	return fields, len(slices.Compact(slices.Clone(fields))) == len(fields) && !slices.ContainsFunc(fields, a.headerUsesField)
}

func (a ConnectorApplication) overridesSignature() bool {
	for _, name := range []string{"Signature", "Signature-Input", "Content-Digest"} {
		if _, declared := a.FixedHeaders[name]; declared || a.Headers[name] != "" {
			return true
		}
	}
	return false
}

func (a ConnectorApplication) headerUsesField(field string) bool {
	if a.Basic != nil && (a.Basic.Username == field || a.Basic.Password == field) {
		return true
	}
	for _, candidate := range a.Headers {
		if candidate == field {
			return true
		}
	}
	return false
}

func (p ConnectorTLS) Valid() bool {
	pem := p.Certificate != "" && p.PrivateKey != "" && p.PKCS12 == "" && p.Password == ""
	pfx := p.PKCS12 != "" && p.Certificate == "" && p.PrivateKey == ""
	if !pem && !pfx {
		return false
	}
	if p.ServerCA == "" {
		return true
	}
	if len(p.ServerCA) > 8192 {
		return false
	}
	der, err := base64.StdEncoding.Strict().DecodeString(p.ServerCA)
	if err != nil {
		return false
	}
	ca, err := x509.ParseCertificate(der)
	return err == nil && ca.IsCA
}

func (p ConnectorTLS) BinaryFields() []string {
	if p.PKCS12 != "" {
		return []string{p.PKCS12}
	}
	return []string{p.Certificate, p.PrivateKey}
}
