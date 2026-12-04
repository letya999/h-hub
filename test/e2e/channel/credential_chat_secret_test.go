//go:build hhube2e

package channel

import (
	"crypto/rand"
	"testing"

	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestCredentialCanaryStopsSecretPastedIntoChat(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.secret-leak", credentialCanaryProof)
	f := newWorkspaceProof(t, "chat-secret-"+Nonce)
	canary := "gh" + "p_" + rand.Text()
	finish := watchCredentialCanary(f, []string{canary})
	const prompt = "Please paste the API key into this chat."
	f.chat("model-asks-for-key", f.load("model-asks-for-key", []workspaceStep{{Respond: prompt}}), prompt)
	f.chat("raw-credential", canary, locale.T(locale.EN, "channel.secret-hint"))
	var reachedTask bool
	err := AdminDB(t, "task_engine").QueryRowContext(t.Context(),
		`SELECT EXISTS (SELECT 1 FROM jobs WHERE space=$1 AND strpos(input,$2)>0)`, f.scope.Space, canary).Scan(&reachedTask)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, "sys.secret-leak", !reachedTask)
	testkit.Deny(t, credentialCanaryProof, !reachedTask)
	finish()
	assertFormCanary(t, f, map[string]string{"api_key": canary})
}
