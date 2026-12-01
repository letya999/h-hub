//go:build hhube2e

package disrupt

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

// TestConnectorAmbiguousCleanupStaysIncomplete proves an unavailable
// resource owner blocks verified-zero completion instead of guessing success.
func TestConnectorAmbiguousCleanupStaysIncomplete(t *testing.T) {
	testkit.Req(t, "cap.connectors.manage")
	owner := "connfinal_" + Nonce
	space := EnsureSpace(t, owner, "main")
	id := strings.ToLower("conn-ambiguous-" + Nonce)
	docker := testkit.NewDocker(t)
	spawn := StackContainer("spawn-controller")
	if err := docker.Kill(t.Context(), spawn); err != nil {
		t.Fatal(err)
	}
	seedConnectorForFinalizer(t, owner, space, id)
	assertNoZeroReceiptFor(t, 3*time.Second, id)
	if err := docker.Restart(t.Context(), spawn); err != nil {
		t.Fatal(err)
	}
	testkit.Poll(t, 30*time.Second, 250*time.Millisecond, func() bool {
		return hasZeroReceipt(t, id)
	})
}

func seedConnectorForFinalizer(t *testing.T, owner, space, id string) {
	t.Helper()
	db := AdminDB(t, "tool_hub")
	stmts := []string{
		`INSERT INTO fsm.machines(kind,id,state,actor) VALUES('connector','` + id + `','deleting','test')`,
		`INSERT INTO connectors(id,owner,space,target,recipe_key) VALUES('` + id + `','` + owner + `','` + space + `','ambiguous','operator:test@1')`,
		`INSERT INTO connector_resources(connector,kind,ref,generation,lease) VALUES('` + id + `','worker','missing-worker','1','missing-lease')`,
		`INSERT INTO fsm.outbox(kind,machine_id,topic,payload) VALUES('connector','` + id + `','connector-finalize','{}')`,
	}
	for _, stmt := range stmts {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}

func assertNoZeroReceiptFor(t *testing.T, wait time.Duration, id string) {
	t.Helper()
	deadline := time.Now().Add(wait)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for time.Now().Before(deadline) {
		if hasZeroReceipt(t, id) {
			t.Fatal("ambiguous connector cleanup completed as success")
		}
		<-tick.C
	}
}

func hasZeroReceipt(t *testing.T, id string) bool {
	t.Helper()
	var exists bool
	err := AdminDB(t, "tool_hub").QueryRowContext(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM connector_zero_receipts WHERE connector=$1)`, id).Scan(&exists)
	return err == nil && exists
}
