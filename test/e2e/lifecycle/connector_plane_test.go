//go:build hhube2e

package lifecycle

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"net"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/peertls"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestLeasedConnectorWorkerReachesOnlyTheProxy(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-egress-proxy.lease-connect")
	const upstream = "recipe-evidence-proof.mcp.hhub.invalid:443"
	listener, err := net.Listen("tcp4", ":443")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	key, err := auth.LoadPrivateKey("/etc/hhub/services/tool-hub/service.key")
	if err != nil {
		t.Fatal(err)
	}
	lease, err := ev1.MintProxyLease(key, ev1.ProxyLease{Recipe: strings.Repeat("a", 64),
		Call: Idem("connector-plane"), Hosts: []string{upstream}, Expires: time.Now().Add(ev1.ProxyLeaseLifetime).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	openConnectorPlaneLease(t, key, lease)
	profile := wv1.Profile{Image: "docker.io/alpine/git@sha256:b0f8f1fe681f50e35fd4e80052035d04e0c5908fda57a11b08e645aeaaebfc62",
		Entrypoint: "/cellinit", Memory: 128 << 20, CPU: 500000000, PIDs: 256,
		OCI: &wv1.OCI{Executor: "mcp", Probe: true, Argv: []string{"/bin/true"}, ProxyLease: lease}}
	worker := claimPostmanFixtureWorker(t, &profile)
	container := strings.TrimSpace(string(DockerOutput(t, "ps", "-q", "--filter", "label=hhub.generation="+worker.Generation)))
	networks := DockerOutput(t, "inspect", container, "--format", "{{range $name, $net := .NetworkSettings.Networks}}{{$name}} {{end}}")
	if got := strings.TrimSpace(string(networks)); got != StackName()+"-connectors" {
		t.Fatalf("worker networks = %q", got)
	}
	header := base64.StdEncoding.EncodeToString([]byte("lease:" + lease))
	if out, err := ExecDocker(container, "/bin/sh", "-ec", connectorPlaneProbe, "plane", upstream, header); err != nil {
		t.Fatalf("connector plane: %v: %s", err, out)
	}
	testkit.Deny(t, "adr.connector-egress-proxy.lease-connect", true)
}

func openConnectorPlaneLease(t *testing.T, key ed25519.PrivateKey, lease string) {
	t.Helper()
	dir := t.TempDir()
	issuer, err := auth.LoadPrivateKey("/etc/hhub/keys/operator.key")
	if err != nil {
		t.Fatal(err)
	}
	defer clear(issuer)
	if err := peertls.Issue(dir, "tool-hub", issuer, key, time.Now()); err != nil {
		t.Fatal(err)
	}
	peer, err := peertls.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(IdentityURL, "")}}
	token, err := id.IssueServiceToken(t.Context(), "tool-hub", "egress-gateway", Idem("connector-plane-token"), key)
	if err != nil {
		t.Fatal(err)
	}
	client := ev1.Client{HTTP: peer.Client(EgressURL, "egress-gateway", token.Token, 5*time.Second)}
	if err := client.ControlProxyLease(t.Context(), ev1.ProxyLeaseControl{Token: lease, Action: ev1.OpenProxyLeaseAction}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.ControlProxyLease(context.Background(), ev1.ProxyLeaseControl{Token: lease, Action: ev1.CloseProxyLease}); err != nil {
			t.Error(err)
		}
	})
}

const connectorPlaneProbe = `for peer in tool-hub:9000 task-engine:9000 model-gateway:9000 spawn-controller:9000 memory-hub:9000 egress-gateway:9000 egress-gateway:9443 "$1"; do
	if nc -z -w1 "${peer%:*}" "${peer##*:}"; then echo "unexpected direct route to $peer"; exit 1; fi
done
status() {
	# Keep the write side open while the proxy dials the upstream.
	{ printf 'CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n\r\n' "$1" "$1" "$2"; sleep 2; } |
		nc -w2 egress-gateway 9080 | head -n 1 | cut -d' ' -f2
}
unauth=$(status "$1" '')
outside=$(status "recipe-evidence-proof.mcp.hhub.invalid:80" "$2")
allowed=$(status "$1" "$2")
echo "CONNECT without lease=$unauth outside lease=$outside approved=$allowed"
test "$unauth/$outside/$allowed" = 407/403/200`
