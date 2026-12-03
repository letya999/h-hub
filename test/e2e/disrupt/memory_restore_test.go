//go:build hhube2e

package disrupt

import (
	"context"
	"crypto/rand"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestMemoryRestoreRebuildsApprovedRecall(t *testing.T) {
	t.Parallel()
	suffix := strings.ToLower(rand.Text())
	scope := mv1.Scope{Owner: "restore-owner-" + suffix, Space: "restore-space-" + suffix}
	source := restoreMemoryClient(t, "http://memory-hub:9000")
	forgotten := seedRestoreRevision(t, source, scope, mv1.Change{Kind: mv1.Capture, Text: "Carnelian retired-memory fixture"})
	seedRestoreRevision(t, source, scope, mv1.Change{Kind: mv1.Forget, Entry: forgotten.Entry})
	kept := seedRestoreRevision(t, source, scope, mv1.Change{Kind: mv1.Capture, Text: "Carnelian retained-memory fixture"})
	restored := restoreMemorySnapshot(t, suffix)
	result, err := restored.Recall(t.Context(), mv1.RecallReq{Scope: scope, Query: "Carnelian"})
	if err != nil || len(result.Results) != 1 || result.Results[0].Revision != kept.Revision || result.Results[0].Text != "Carnelian retained-memory fixture" {
		t.Fatalf("restored index recalled %+v: %v", result, err)
	}
	result, err = restored.Recall(t.Context(), mv1.RecallReq{Scope: scope, Refs: []string{forgotten.Revision}})
	if err != nil || len(result.Results) != 0 {
		t.Fatalf("restored forgotten record: %+v %v", result, err)
	}
}

func restoreMemoryClient(t *testing.T, url string) mv1.Client {
	t.Helper()
	key, err := auth.LoadPrivateKey("/etc/hhub/services/tool-hub/service.key")
	if err != nil {
		t.Fatal(err)
	}
	issuer := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(IdentityURL, "")}}
	tok, err := issuer.IssueServiceToken(t.Context(), "tool-hub", "memory-hub", rand.Text(), key)
	if err != nil {
		t.Fatal(err)
	}
	return mv1.Client{HTTP: httpapi.NewClient(url, tok.Token)}
}

func seedRestoreRevision(t *testing.T, c mv1.Client, scope mv1.Scope, change mv1.Change) mv1.PublishResp {
	t.Helper()
	job := rand.Text()
	p, err := c.Stage(t.Context(), mv1.StageReq{Scope: scope, Change: change, Job: job, Run: "restore-fixture"}, rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Publish(t.Context(), mv1.PublishReq{Scope: scope, Job: job, Proposal: p.ID, Hash: p.Hash, Approval: rand.Text(), StartBy: time.Now().Add(mv1.StartWithin).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func restoreMemorySnapshot(t *testing.T, suffix string) mv1.Client {
	t.Helper()
	postgres := StackContainer("postgres")
	database := "memory_copy_" + suffix
	volume := "memory-copy-" + suffix
	container := "memory-rebuild-" + suffix
	DockerOutput(t, "exec", postgres, "createdb", "-U", "postgres", database)
	DockerOutput(t, "volume", "create", volume)
	t.Cleanup(func() {
		if t.Failed() {
			cleanupMemoryDocker(t, "logs", container)
		}
		cleanupMemoryDocker(t, "rm", "-f", container)
		cleanupMemoryDocker(t, "volume", "rm", volume)
		cleanupMemoryDocker(t, "exec", postgres, "dropdb", "-U", "postgres", database)
	})
	restoreMemoryFiles(t, postgres, database, volume)
	dsn := "postgres://postgres@postgres:5432/" + database + "?sslmode=disable"
	image := strings.TrimSpace(string(DockerOutput(t, "inspect", "--format", "{{.Image}}", StackContainer("memory-hub"))))
	DockerOutput(t, "run", "-d", "--name", container, "--network", StackName(),
		"-e", "HHUB_SUB=memory-hub", "-e", "HHUB_DSN="+dsn, "-e", "HHUB_KEYS=/etc/hhub", "-e", "HHUB_MEMORY_VAULT=/memory-vault",
		"-v", StackVolume("keys-memory-hub")+":/etc/hhub:ro", "-v", volume+":/memory-vault", image)
	url := "http://" + container + ":9000"
	client := &http.Client{Timeout: 3 * time.Second}
	testkit.Poll(t, time.Minute, 250*time.Millisecond, func() bool {
		r, err := client.Get(url + "/healthz")
		if err != nil {
			return false
		}
		return r.Body.Close() == nil && r.StatusCode == http.StatusOK
	})
	return restoreMemoryClient(t, url)
}

func restoreMemoryFiles(t *testing.T, postgres, database, volume string) {
	t.Helper()
	const restore = `
. /src/tools/backup/memory-files.sh
mkdir "$1/db"
capture_memory_files "$1" "$2" "$3"
memory_archive restore "$4" < "$1/memory-vault.tar.gz"
docker exec -i "$3" pg_restore -U postgres --no-owner --no-acl --exit-on-error -d "$5" < "$1/db/memory_hub.dump"
docker exec "$3" psql -U postgres -d "$5" -v ON_ERROR_STOP=1 -c 'DELETE FROM memory_terms'
`
	cmd := exec.CommandContext(t.Context(), "sh", "-ec", restore, "memory-rehearsal", t.TempDir(), StackVolume("memory-vault"), postgres, volume, database)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("archive and restore memory: %v\n%s", err, out)
	}
}

func cleanupMemoryDocker(t *testing.T, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
		t.Errorf("memory cleanup %v: %v\n%s", args, err, out)
	} else if args[0] == "logs" {
		t.Log(string(out))
	}
}
