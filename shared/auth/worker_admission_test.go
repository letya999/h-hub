package auth

import (
	"crypto/ed25519"
	"testing"
	"time"
)

func TestWorkerAdmissionBindsBodyAndExpiry(t *testing.T) {
	t.Parallel()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	expires := now.Add(time.Minute)
	body := []byte(`{"owner":"alice","space":"home","digest":"abc"}`)
	raw, err := SignWorkerAdmission(key, body, expires)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyWorkerAdmission(pub, raw, body, now); err != nil {
		t.Fatal(err)
	}
	for _, trial := range []struct {
		name string
		key  ed25519.PublicKey
		body []byte
		now  time.Time
	}{
		{"changed owner", pub, []byte(`{"owner":"bob","space":"home","digest":"abc"}`), now},
		{"changed operation", pub, append([]byte("PinWorkerImage\x00"), body...), now},
		{"expired", pub, body, expires},
		{"different signer", other, body, now},
	} {
		if err := VerifyWorkerAdmission(trial.key, raw, trial.body, trial.now); err == nil {
			t.Errorf("admission accepted with %s", trial.name)
		}
	}
}
