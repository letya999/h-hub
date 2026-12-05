package v1

import "testing"

func TestPeerBindingValidatesCredentialNames(t *testing.T) {
	t.Parallel()
	for _, binding := range []PeerBinding{{}, {Credential: "ACCESS_KEY"}, {Credential: "ACCESS_KEY,APP_KEY"}} {
		if !binding.Valid() {
			t.Errorf("refused supported peer binding %+v", binding)
		}
	}
	for _, binding := range []PeerBinding{{Credential: "APP_KEY,ACCESS_KEY"}, {Credential: "ACCESS_KEY,ACCESS_KEY"},
		{Credential: "ACCESS_KEY,"}, {Credential: "A,B,C,D,E,F,G,H,I"}, {Credential: "access_key"}} {
		if binding.Valid() {
			t.Errorf("accepted invalid peer binding %+v", binding)
		}
	}
}

func TestCredentialEnvFileSharesTheWorkerSlot(t *testing.T) {
	t.Parallel()
	if got := CredentialEnvFile(WorkerSocket); got != "/run/hhub-worker/credential-env" {
		t.Errorf("unexpected container credential path %q", got)
	}
	if got := CredentialEnvFile(SocketPath(3)); got != "/run/hhub-worker-slots/3/credential-env" {
		t.Errorf("unexpected host credential path %q", got)
	}
}
