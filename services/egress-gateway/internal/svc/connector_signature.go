package svc

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type signedConnectorPeer struct {
	next   http.RoundTripper
	signer crypto.Signer
	keyID  string
}

func connectorSecurityClient(client *http.Client, access ev1.ConnectorAccess, fields map[string]string) (*http.Client, error) {
	if profile := access.Application.MTLS; profile != nil {
		secure, err := clientWithConnectorTLS(client, *profile, fields)
		if err != nil {
			return nil, err
		}
		client = secure
	}
	if profile := access.Application.Signature; profile != nil {
		peer, err := connectorRequestSigner(client.Transport, *profile, fields[profile.Key])
		if err != nil {
			return nil, err
		}
		copy := *client
		copy.Transport = peer
		client = &copy
	}
	return client, nil
}

func connectorRequestSigner(next http.RoundTripper, p ev1.ConnectorSignature, value string) (signedConnectorPeer, error) {
	seed, err := base64.StdEncoding.Strict().DecodeString(value)
	defer clear(seed)
	if err != nil || len(seed) != ed25519.SeedSize {
		return signedConnectorPeer{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return signedConnectorPeer{next: next, signer: ed25519.NewKeyFromSeed(seed), keyID: p.KeyID}, nil
}

func (p signedConnectorPeer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	digest, err := signedBodyDigest(r)
	if err != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	const components = `("@method" "@target-uri" "content-digest")`
	now := time.Now().Unix()
	params := fmt.Sprintf(`%s;created=%d;expires=%d;nonce="%s";keyid="%s";alg="ed25519"`, components, now, now+30, rand.Text(), p.keyID)
	base := fmt.Sprintf("\"@method\": %s\n\"@target-uri\": %s\n\"content-digest\": %s\n\"@signature-params\": %s",
		r.Method, r.URL.String(), digest, params)
	sig, err := p.signer.Sign(rand.Reader, []byte(base), crypto.Hash(0))
	if err != nil {
		return nil, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	r.Header.Set("Content-Digest", digest)
	r.Header.Set("Signature-Input", "hhub="+params)
	r.Header.Set("Signature", "hhub=:"+base64.StdEncoding.EncodeToString(sig)+":")
	resp, err := p.next.RoundTrip(r)
	if err != nil {
		return nil, fmt.Errorf("send signed connector request: %w", err)
	}
	return resp, nil
}

func signedBodyDigest(r *http.Request) (string, error) {
	var raw []byte
	if r.Body != nil && r.Body != http.NoBody {
		var readErr error
		raw, readErr = io.ReadAll(io.LimitReader(r.Body, maxResponse+1))
		if err := errors.Join(readErr, r.Body.Close()); err != nil || len(raw) > maxResponse {
			return "", fmt.Errorf("invalid signed body")
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
	}
	sum := sha256.Sum256(raw)
	return "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":", nil
}
