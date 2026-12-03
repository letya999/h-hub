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
	"github.com/letya999/h-hub/internal/descriptor"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

// The restore cases checkpoint the same installation, so their writes run in sequence.
func TestMemoryRestoreRebuildsApprovedRecall(t *testing.T) {
	testkit.Req(t, "adr.memory-erase.no-resurrection")
	suffix := strings.ToLower(rand.Text())
	scope := mv1.Scope{Owner: "restore-owner-" + suffix, Space: "restore-space-" + suffix}
	source := restoreMemoryClient(t, "http://memory-hub:9000")
	forgotten := seedRestoreRevision(t, source, scope, mv1.Change{Kind: mv1.Add, Text: "Carnelian retired-memory fixture"})
	kept := seedRestoreRevision(t, source, scope, mv1.Change{Kind: mv1.Add, Text: "Carnelian retained-memory fixture"})
	restored := restoreMemorySnapshot(t, suffix, func() {
		seedRestoreRevision(t, source, scope, mv1.Change{Kind: mv1.Forget, Entry: forgotten.Entry})
	})
	result, err := restored.Recall(t.Context(), mv1.RecallReq{Scope: scope, Query: "Carnelian"})
	if err != nil || len(result.Results) != 1 || result.Results[0].Revision != kept.Revision || result.Results[0].Text != "Carnelian retained-memory fixture" {
		t.Fatalf("restored index recalled %+v: %v", result, err)
	}
	result, err = restored.Recall(t.Context(), mv1.RecallReq{Scope: scope, Refs: []string{forgotten.Revision}})
	if err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, "adr.memory-erase.no-resurrection", len(result.Results) == 0)
}

func TestMemoryRestoreHonorsConversationPurge(t *testing.T) {
	testkit.Req(t, "adr.memory-erase.no-resurrection")
	suffix := strings.ToLower(rand.Text())
	scope := mv1.Scope{Owner: "purge-owner-" + suffix, Space: "purge-space-" + suffix}
	source := restoreMemoryClient(t, "http://memory-hub:9000")
	remember := func(origin, line string) {
		t.Helper()
		_, err := source.Remember(t.Context(), mv1.RememberReq{Scope: scope, Job: rand.Text(), Run: rand.Text(), Origin: origin,
			Path: "preferences.md", Summary: "Preferences", Line: line, UserTurn: true,
			Limits: mv1.Limits{File: 2048, Vault: 8192, Pinned: 1024, InboxDays: 5}}, rand.Text())
		if err != nil {
			t.Fatal(err)
		}
	}
	remember("chat-faded", "Saffron mornings are retired.")
	remember("chat-faded", "Saffron afternoons are retired.")
	remember("chat-current", "Saffron evenings are retained.")
	restored := restoreMemorySnapshot(t, suffix, func() {
		seedRestoreRevision(t, source, scope, mv1.Change{Kind: mv1.Purge, Source: "conversation:chat-faded"})
	})
	res, err := restored.Recall(t.Context(), mv1.RecallReq{Scope: scope, Query: "saffron"})
	if err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, "adr.memory-erase.no-resurrection", len(res.Results) == 1 && res.Results[0].Text == "Saffron evenings are retained.")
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

func restoreMemorySnapshot(t *testing.T, suffix string, afterSnapshot func()) mv1.Client {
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
	restoreMemoryFiles(t, postgres, database, volume, afterSnapshot)
	dsn := "postgres://postgres@postgres:5432/" + database + "?sslmode=disable"
	image := strings.TrimSpace(string(DockerOutput(t, "inspect", "--format", "{{.Image}}", StackContainer("memory-hub"))))
	desc, err := descriptor.Load("/src/deploy/descriptor.yaml")
	if err != nil {
		t.Fatal(err)
	}
	DockerOutput(t, "run", "-d", "--name", container, "--network", StackName(),
		"-e", "HHUB_SUB=memory-hub", "-e", "HHUB_DSN="+dsn, "-e", "HHUB_KEYS=/etc/hhub", "-e", "HHUB_MEMORY_VAULT=/memory-vault",
		"-e", "HHUB_ENDPOINTS="+desc.Endpoints().String(),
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

func restoreMemoryFiles(t *testing.T, postgres, database, volume string, afterSnapshot func()) {
	t.Helper()
	const capture = `
. /src/tools/backup/memory-files.sh
mkdir "$1/db"
capture_memory_files "$1" "$2" "$3"
`
	const restore = `
. /src/tools/backup/memory-files.sh
memory_archive restore "$3" < "$1/memory-vault.tar.gz"
docker exec -i "$2" pg_restore -U postgres --no-owner --no-acl --exit-on-error -d "$4" < "$1/db/memory_hub.dump"
copy_memory_erasure_evidence "$2" "$2" "$4"
`
	dir := t.TempDir()
	runMemoryRestore(t, capture, dir, StackVolume("memory-vault"), postgres)
	afterSnapshot()
	runMemoryRestore(t, restore, dir, postgres, volume, database)
}

func runMemoryRestore(t *testing.T, script string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", append([]string{"-ec", script, "memory-rehearsal"}, args...)...)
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
