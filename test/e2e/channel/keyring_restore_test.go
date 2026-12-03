//go:build hhube2e

package channel

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestRestoreDrillReconcilesLiveKeyringBindings(t *testing.T) {
	const proof = "adr.keyring-recovery.coherent-restore"
	testkit.Req(t, proof)
	if StackName() == "hhub" {
		t.Fatal("keyring restore acceptance requires an isolated test project")
	}
	fixture := newRestoreFixture(t)
	const peer = "mock-form-proof"
	secret := rand.Text()
	serveFormMCP(t, formPeer{name: peer, header: "Bearer " + secret})
	f := newWorkspaceProof(t, "credential-restore-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.review"]}}`)
	p := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.review"]},"config":{"approvals":{"mode":"ask"}}}`)
	endpoint := "https://" + peer + ".mcp.hhub.invalid/mcp"
	retained := bindForRestore(t, f, p.Digest, "restorekeep", endpoint, secret)
	revoked := bindForRestore(t, f, p.Digest, "restorerevoke", endpoint, secret)
	fixture.startExternalBroker(t)
	external := bindForRestore(t, f, p.Digest, "restoreexternal", endpoint, secret)
	for _, tool := range []string{retained, revoked, external} {
		f.script(tool, []workspaceCheck{{tool, "{}", "credential-verified-in-mock"}})
	}
	fixture.run(t, "backup.sh")
	deleteConnectorAndVerifyZero(t, f, p.Digest, "restorerevoke", revoked)
	fixture.run(t, "recovery-evidence.sh")
	report := fixture.run(t, "restore-drill.sh")
	if !strings.Contains(report, `"Retained":1`) {
		t.Fatal("the unchanged local binding was not retained")
	}
	testkit.Deny(t, proof, strings.Contains(report, `{"Retained":1,"Reauthorize":1,"Relink":1}`))
	t.Log(strings.TrimSpace(report))
}

func bindForRestore(t *testing.T, f *workspaceProof, digest, target, endpoint, secret string) string {
	t.Helper()
	offer := accountFormOffer(t, f, target, endpoint)
	submitMockForm(t, offer.link, "http://"+offer.link.Host, map[string]string{"api_key": secret}, http.StatusNoContent)
	return offer.waitForTool(t, f, digest)
}

type restoreFixture struct {
	runner, image, recovery, archive string
}

func newRestoreFixture(t *testing.T) restoreFixture {
	t.Helper()
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	s := restoreFixture{runner: host, image: imageID(t, host), recovery: "recovery-keys-" + Nonce, archive: "recovery-bundle-" + Nonce}
	for _, volume := range []string{s.recovery, s.archive} {
		DockerOutput(t, "volume", "create", volume)
		t.Cleanup(func() { DockerOutput(t, "volume", "rm", volume) })
	}
	s.docker(t, "none", "sh", "-ec", `umask 077
go run ./tools/recovery keygen /run/hhub-recovery
cp /etc/hhub/keys/operator.pub /run/hhub-recovery/operator.pub`)
	return s
}

func (s restoreFixture) run(t *testing.T, script string) string {
	t.Helper()
	return s.docker(t, StackName(), "sh", "/src/tools/backup/"+script)
}

func (s restoreFixture) docker(t *testing.T, network string, command ...string) string {
	t.Helper()
	args := []string{"run", "--rm", "--network", network, "--volumes-from", s.runner,
		"--tmpfs", "/recovery:rw,noexec,nosuid,nodev,size=1g", "-e", "HHUB_PROJECT=" + StackName(),
		"-e", "HHUB_RESTORE_SUBNET=" + testkit.Env("HHUB_RESTORE_SUBNET", ""),
		"-v", s.recovery + ":/run/hhub-recovery", "-v", s.archive + ":/backup", s.image}
	return string(DockerOutput(t, append(args, command...)...))
}

func imageID(t *testing.T, container string) string {
	t.Helper()
	return strings.TrimSpace(string(DockerOutput(t, "inspect", "--format", "{{.Image}}", container)))
}

func (s restoreFixture) startExternalBroker(t *testing.T) {
	t.Helper()
	socket := "recovery-bus-" + Nonce
	keys := "recovery-broker-keys-" + Nonce
	for _, volume := range []string{socket, keys} {
		DockerOutput(t, "volume", "create", volume)
		t.Cleanup(func() { DockerOutput(t, "volume", "rm", volume) })
	}
	startRestoreSecretService(t, socket)
	DockerOutput(t, "run", "--rm", "--network", "none", "-v", StackVolume("keys-credential-broker")+":/source:ro",
		"-v", keys+":/target", s.image, "sh", "-ec", `cp -a /source/. /target/
printf '%s\n' '{"managed":"system","secret_service":{"system":"/run/hhub-keyring/bus.sock"}}' >/target/connector-sources.json`)
	s.replaceBroker(t, socket, keys)
}

func startRestoreSecretService(t *testing.T, socket string) {
	t.Helper()
	name := "recovery-keyring-" + Nonce
	if err := exec.CommandContext(t.Context(), "docker", "image", "inspect", "hhub-keyring:local").Run(); err != nil {
		DockerOutput(t, "build", "-f", "deploy/keyring.Dockerfile", "-t", "hhub-keyring:local", ".")
	}
	DockerOutput(t, "run", "-d", "--network", "none", "--name", name, "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--tmpfs", "/tmp", "-v", socket+":/run/hhub-keyring", "--entrypoint", "/bin/sh", "hhub-keyring:local", "-ec",
		"umask 077; printf %s fixture-unlock >/run/keyring-unlock; exec /bin/sh /usr/local/bin/hhub-keyring")
	t.Cleanup(func() { DockerOutput(t, "rm", "-f", name) })
	DockerOutput(t, "exec", name, "timeout", "20", "sh", "-ec", `
export DBUS_SESSION_BUS_ADDRESS=unix:path=/run/hhub-keyring/bus.sock
until dbus-send --session --print-reply --reply-timeout=1000 --dest=org.freedesktop.secrets /org/freedesktop/secrets/collection/login org.freedesktop.DBus.Properties.Get string:org.freedesktop.Secret.Collection string:Locked 2>/dev/null | grep -q 'boolean false'; do
  sleep 0.2
done`)
}

func (s restoreFixture) replaceBroker(t *testing.T, socket, keys string) {
	t.Helper()
	name := StackContainer("credential-broker")
	image := imageID(t, name)
	old := fmt.Sprintf("%s-before-%s", name, Nonce)
	DockerOutput(t, "stop", name)
	DockerOutput(t, "rename", name, old)
	t.Cleanup(func() {
		DockerOutput(t, "rename", old, name)
		DockerOutput(t, "start", name)
	})
	DockerOutput(t, "run", "-d", "--name", name, "--network", StackName(), "--network-alias", "credential-broker", "--volumes-from", old,
		"-v", keys+":/etc/hhub:ro", "-v", socket+":/run/hhub-keyring", "-e", "HHUB_SUB=credential-broker", "-e", "HHUB_KEYS=/etc/hhub",
		"-e", "HHUB_ENDPOINTS="+EndpointEnv(), "-e", "HHUB_DB_PATH=/data/broker.db",
		"-e", "HHUB_DB_KEY=/run/hhub-secrets/credential_broker-db-key", "-e", "HHUB_KEK_PATH=/run/hhub-secrets/seal-kek", image)
	t.Cleanup(func() { DockerOutput(t, "rm", "-f", name) })
	waitPublicService(t, name)
}
