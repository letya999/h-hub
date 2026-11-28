//go:build hhube2e

package lifecycle

import (
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

// TestServiceEdgeMatrix proves the two independent axes of the
// deployment matrix on the running stack: a declared caller operation
// succeeds, while the same valid caller is forbidden on an operation
// its descriptor edge does not declare.
//
// req: sys.service-edge
func TestServiceEdgeMatrix(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.service-edge", "adr.service-edges.edge-required")
	owner := "edge_" + Nonce
	space := EnsureSpace(t, owner, Idem("edge-space", owner))
	cid := warmRuntime(t, OwnerSpace{Owner: owner, Space: space})
	token := TaskServiceSpawnToken(t, space)
	status := func(op, body string) string {
		cmd := exec.CommandContext(t.Context(), "docker", "exec", "-i", cid, "curl",
			"--silent", "--show-error", "--max-time", "5", "--output", "/dev/null",
			"--write-out", "%{http_code}", "--config", "-", "--json", body,
			"http://spawn-controller:9000/v1/"+op)
		cmd.Stdin = strings.NewReader(fmt.Sprintf("header = \"Authorization: Bearer %s\"\n", token))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("runtime could not call %s: %v: %s", op, err, out)
		}
		return string(out)
	}
	if got := status("ResolveSpec", fmt.Sprintf(`{"space":%q}`, space)); got != fmt.Sprint(http.StatusOK) {
		t.Fatalf("declared ResolveSpec edge: got HTTP %s, want %d", got, http.StatusOK)
	}
	got := status("WatchdogStatus", "{}")
	if got != fmt.Sprint(http.StatusForbidden) {
		t.Fatalf("undeclared WatchdogStatus edge: got HTTP %s, want %d", got, http.StatusForbidden)
	}
	testkit.Deny(t, "adr.service-edges.edge-required", true)
}
