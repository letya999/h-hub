package v1

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"encoding/json"
	"fmt"
	"time"

	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const (
	WorkerRecipientPurpose = "connector-worker-recipient"
	workerEnvelopePurpose  = "connector-worker-credential"
)

type WorkerRecipient struct {
	Owner, Space, Scope, Launch, Call string
	Public                            []byte
}

type WorkerCredentialReq struct {
	AcquireConnectorReq
	Recipient WorkerRecipient
	Proof     string
	Fields    []string `json:"fields,omitempty"`
}

type WorkerCredential struct{ Envelope, Decision string }

func (c Client) SealWorkerCredential(ctx context.Context, r WorkerCredentialReq) (WorkerCredential, error) {
	return call(ctx, c.T, "SealWorkerCredential", r, &WorkerCredential{})
}

type workerEnvelope struct {
	Ciphertext []byte
	Expires    int64
}

func SealWorkerValue(issuer ed25519.PrivateKey, recipient WorkerRecipient, value string, expiry int64) (string, error) {
	if len(issuer) != ed25519.PrivateKeySize {
		return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	key, err := ecdh.P256().NewPublicKey(recipient.Public)
	if err != nil {
		return "", fmt.Errorf("parse worker recipient: %w", err)
	}
	raw, err := sealHPKE(key, []byte(recipient.Call), workerEnvelopePurpose, []byte(value))
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(workerEnvelope{Ciphertext: raw, Expires: expiry})
	if err != nil {
		return "", fmt.Errorf("encode worker credential envelope: %w", err)
	}
	signed, err := auth.Sign(issuer, workerEnvelopePurpose, payload)
	if err != nil {
		return "", fmt.Errorf("sign worker credential envelope: %w", err)
	}
	return signed, nil
}

func OpenWorkerValue(key *ecdh.PrivateKey, issuer ed25519.PublicKey, envelope, call string, now time.Time) ([]byte, error) {
	token, err := auth.Parse(envelope)
	var payload workerEnvelope
	if err != nil || len(issuer) != ed25519.PublicKeySize || token.Purpose != workerEnvelopePurpose ||
		token.Verify(issuer) != nil || json.Unmarshal(token.Payload, &payload) != nil || payload.Expires <= now.Unix() {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return OpenHPKE(key, []byte(call), workerEnvelopePurpose, payload.Ciphertext)
}

func sealHPKE(key *ecdh.PublicKey, aad []byte, info string, value []byte) ([]byte, error) {
	public, err := hpke.NewDHKEMPublicKey(key)
	if err != nil {
		return nil, fmt.Errorf("prepare HPKE public key: %w", err)
	}
	enc, sender, err := hpke.NewSender(public, hpke.HKDFSHA256(), hpke.AES128GCM(), []byte(info))
	if err != nil {
		return nil, fmt.Errorf("prepare HPKE sender: %w", err)
	}
	sealed, err := sender.Seal(aad, value)
	if err != nil {
		return nil, fmt.Errorf("seal HPKE recipient payload: %w", err)
	}
	return append(enc, sealed...), nil
}

// OpenHPKE opens a P-256 envelope whose encapsulation precedes its ciphertext.
func OpenHPKE(key *ecdh.PrivateKey, aad []byte, info string, ciphertext []byte) ([]byte, error) {
	const encLen = 65
	if len(ciphertext) <= encLen {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	private, err := hpke.NewDHKEMPrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("prepare HPKE private key: %w", err)
	}
	recipient, err := hpke.NewRecipient(ciphertext[:encLen], private, hpke.HKDFSHA256(), hpke.AES128GCM(), []byte(info))
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	raw, err := recipient.Open(aad, ciphertext[encLen:])
	if err != nil {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return raw, nil
}
