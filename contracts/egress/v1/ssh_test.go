package v1

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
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

func TestSSHVerificationRequiresAReviewedCommand(t *testing.T) {
	t.Parallel()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	command := SSHCommand{Host: "peer.example", Port: 22, User: "proof", Tool: "read",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))),
		Launch: wv1.CommandTemplate{Argv: []string{"/bin/echo", "{name}"}, TimeoutMillis: 2000, OutputBytes: 1024,
			Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["name"],
				"properties":{"name":{"type":"string","pattern":"^[a-z]+$"}}}`)}}
	if command.Valid() {
		t.Fatal("SSH login without an approved verification command was accepted")
	}
	command.Probe = json.RawMessage(`{"name":"probe"}`)
	request := SSHRequest{Command: command, Verify: true, Binding: cv1.ConnectorBinding{
		Request: "approved-ssh", Owner: "owner", Space: "space", Recipe: "command:ssh@1", Scope: command.Scope(), Fields: SSHPrivateKeyField}}
	argv, err := request.ReviewedArgv()
	if err != nil || !slices.Equal(argv, []string{"/bin/echo", "probe"}) {
		t.Fatalf("verification did not bind the reviewed command: %v %v", argv, err)
	}
	request.Arguments = json.RawMessage(`{"name":"other"}`)
	if _, err := request.ReviewedArgv(); err == nil {
		t.Fatal("caller arguments replaced the approved verification command")
	}
}
