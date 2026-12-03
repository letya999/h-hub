package v1

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSSHHostKeyPinsModernAlgorithms(t *testing.T) {
	t.Parallel()
	ed, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, pin := range []struct {
		key  any
		want []string
	}{
		{ed, []string{ssh.KeyAlgoED25519}},
		{ec.Public(), []string{ssh.KeyAlgoECDSA256}},
		{r.Public(), []string{ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512}},
	} {
		public, err := ssh.NewPublicKey(pin.key)
		if err != nil {
			t.Fatal(err)
		}
		command := SSHCommand{HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))}
		got, algorithms, err := command.PinnedHostKey()
		if err != nil || got.Type() != public.Type() || !slices.Equal(algorithms, pin.want) {
			t.Fatalf("unexpected algorithms for %s: %v, %v", public.Type(), algorithms, err)
		}
	}
}
