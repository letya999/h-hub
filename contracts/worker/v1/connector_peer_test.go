package v1

import "testing"

func TestPeerBindingValidatesCredentialNames(t *testing.T) {
	t.Parallel()
	for _, binding := range []PeerBinding{{}, {Credential: "ACCESS_KEY"},
		{Credential: "ACCESS_KEY,APP_KEY", URL: "API_BASE"}, {FileEnv: "TOKEN_FILE", URL: "API_BASE", JSONKey: "token"}} {
		if !binding.Valid() {
			t.Errorf("refused supported peer binding %+v", binding)
		}
	}
	for _, binding := range []PeerBinding{{URL: "API_BASE"}, {Credential: "APP_KEY,ACCESS_KEY"},
		{Credential: "ACCESS_KEY,ACCESS_KEY"}, {Credential: "ACCESS_KEY,APP_KEY", URL: "APP_KEY"},
		{Credential: "ACCESS_KEY,"}, {Credential: "A,B,C,D,E,F,G,H,I"}, {FileEnv: "TOKEN_FILE"},
		{FileEnv: "TOKEN_FILE", URL: "TOKEN_FILE"}, {JSONKey: "token"}, {FileEnv: "TOKEN_FILE", URL: "API_BASE", JSONKey: "invalid:key"}} {
		if binding.Valid() {
			t.Errorf("accepted invalid peer binding %+v", binding)
		}
	}
}
