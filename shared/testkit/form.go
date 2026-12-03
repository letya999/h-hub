package testkit

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/json"
	"testing"
)

func SealForm(t testing.TB, publicKey, aad []byte, info string, fields map[string]string) []byte {
	t.Helper()
	key, err := ecdh.P256().NewPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	public, err := hpke.NewDHKEMPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	enc, sender, err := hpke.NewSender(public, hpke.HKDFSHA256(), hpke.AES128GCM(), []byte(info))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sender.Seal(aad, raw)
	if err != nil {
		t.Fatal(err)
	}
	return append(enc, sealed...)
}
