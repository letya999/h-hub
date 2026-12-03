package svc

import (
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestSSHRejectsAnUnreviewedHostKeyBeforeLease(t *testing.T) {
	t.Parallel()
	creds := Credentials{}
	_, err := creds.sshExec(t.Context(), ev1.SSHRequest{Command: ev1.SSHCommand{Host: "reviewed.example", Port: 22,
		User: "operator", HostKey: "ssh-ed25519 key\n* ssh-ed25519 unexpected"}})
	if herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("invalid peer key reached credential acquisition: %v", err)
	}
}
