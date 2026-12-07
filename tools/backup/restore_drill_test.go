package backup

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/letya999/h-hub/internal/descriptor"
)

// The restored runtime needs every service named by its rendered config.
func TestRestoreDrillRunsToolHub(t *testing.T) {
	t.Parallel()
	script := readBackupScript(t, "restore-drill.sh")
	if !regexp.MustCompile(`recovery_services="[^"]*tool-hub`).MatchString(readBackupScript(t, "keyring.sh")) {
		t.Fatal("tool-hub missing from the key-volume service list")
	}
	for _, want := range []string{
		"--network-alias \"$(endpoint_host tool-hub)\"",
		`"tool-hub:$toolhub"`,
		"model_gateway tool_hub",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("restore-drill.sh missing %q", want)
		}
	}
}

// The backup's most valuable payload is the sealed secrets base, so
// the drill must open it: credential-broker boots on the restored
// snapshot with the backed-up key (a boot means cipher_version matched
// and the base opened), then its connection listing is diffed against
// the listing the backup recorded. Secret values are never read.
func TestRestoreDrillRunsCredentialBroker(t *testing.T) {
	t.Parallel()
	script := readBackupScript(t, "restore-drill.sh")
	if !regexp.MustCompile(`recovery_services="[^"]*credential-broker`).MatchString(readBackupScript(t, "keyring.sh")) {
		t.Fatal("credential-broker missing from the key-volume service list")
	}
	for _, want := range []string{
		"--network-alias \"$(endpoint_host credential-broker)\"",
		`"credential-broker:$broker"`,
		"broker-snapshot.db",
		"broker-db-key",
		"broker-connections.txt",
		"recovery-serve",
		"secret list",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("restore-drill.sh missing %q", want)
		}
	}
}

// The drill can diff restored connections only if backup.sh records
// the listing next to the snapshot.
func TestBackupRecordsConnectionListing(t *testing.T) {
	t.Parallel()
	script := readBackupScript(t, "backup.sh")
	for _, want := range []string{"secret list", "broker-connections.txt"} {
		if !strings.Contains(script, want) {
			t.Fatalf("backup.sh missing %q", want)
		}
	}
}

func TestRestoreDrillKeepsWorkspaceAndProjectionsWithTheirOwners(t *testing.T) {
	t.Parallel()
	script := readBackupScript(t, "restore-drill.sh")
	lines := strings.Split(script, "\n")
	const workspaceMount = `-v "$workspace:$workspace_path"`
	const projectionMount = `-v "$projections:$projection_path"`
	spawn := drillRunBlock(lines, "spawn-controller")
	toolHub := drillRunBlock(lines, "tool-hub")
	if !strings.Contains(spawn, `"$worker_sockets:/run/hhub-worker-slots"`) ||
		!strings.Contains(drillRunBlock(lines, "egress-gateway"), "--network-alias egress-control") {
		t.Fatal("restore drill must give spawn-controller its worker sockets and egress its listen address")
	}
	if strings.Contains(spawn, projectionMount) || strings.Contains(spawn, workspaceMount) {
		t.Fatalf("spawn-controller restore mounts: %q", spawn)
	}
	if !strings.Contains(toolHub, workspaceMount) || !strings.Contains(toolHub, projectionMount) {
		t.Fatalf("tool-hub restore mounts: %q", toolHub)
	}
	restore := strings.Index(script, `workspace_archive revision-restore "$projections"`)
	boot := strings.Index(script, `--name "$toolhub" --network "$net"`)
	if restore < 0 || boot < 0 || restore >= boot {
		t.Fatal("skill revisions must be restored before tool-hub starts")
	}
}

func TestBackupChecksumsUserAndRevisionArchives(t *testing.T) {
	t.Parallel()
	backup := readBackupScript(t, "backup.sh")
	for _, want := range []string{
		`workspace_archive user-capture "$workspace_volume" > "$dest/workspace.tar.gz"`,
		`capture_skill_files "$dest" "$projection_volume"`,
		"workspace-format workspace.tar.gz skill-revisions.tar.gz",
	} {
		if !strings.Contains(backup, want) {
			t.Fatalf("backup.sh missing %q", want)
		}
	}
	restore := readBackupScript(t, "restore-drill.sh")
	for _, want := range []string{
		"verify_backup_member workspace-format",
		`test "$(cat "$dir/workspace-format")" = 3`,
		"verify_backup_member workspace.tar.gz",
		"verify_backup_member skill-revisions.tar.gz",
		"verify_backup_member skill-probe",
		`workspace_archive user-restore "$workspace" < "$dir/workspace.tar.gz"`,
		`workspace_archive revision-restore "$projections" < "$dir/skill-revisions.tar.gz"`,
	} {
		if !strings.Contains(restore, want) {
			t.Fatalf("restore-drill.sh missing %q", want)
		}
	}
}

func TestRestoreDrillVerifiesDatabaseAndSkillRevisionsBeforeBoot(t *testing.T) {
	t.Parallel()
	script := readBackupScript(t, "restore-drill.sh")
	last := -1
	for _, step := range []string{
		`verify_backup_member "db/$db.dump"`,
		`pg_restore -U postgres`,
		`workspace_archive revision-restore "$projections"`,
		`skill-files verify`,
		`--name "$spawn" --network "$net"`,
		`--name "$toolhub" --network "$net"`,
	} {
		index := strings.Index(script, step)
		if index <= last {
			t.Fatalf("missing or out-of-order restore step %q", step)
		}
		last = index
	}
	if !strings.Contains(script, `registry_tool="hhub-restore-probe-passport-$id"`) || !strings.Contains(script, `docker rm -f "$operator_conf" "$registry_tool"`) {
		t.Fatal("restore drill must name the passport probe and clean it up on failure")
	}
}

// Check the descriptor's environment contract before a service's
// startup failure can be mistaken for a restore timeout.
func TestRestoreDrillCarriesDeclaredEnv(t *testing.T) {
	t.Parallel()
	script := readBackupScript(t, "restore-drill.sh")
	desc, err := descriptor.Load(filepath.Join("..", "..", "deploy", "descriptor.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string][]string{}
	for _, svc := range desc.Services {
		declared[svc.Name] = svc.Env
	}
	lines := strings.Split(script, "\n")
	for _, svc := range []string{
		"task-engine", "channel-hub", "model-gateway",
		"spawn-controller", "tool-hub", "credential-broker",
	} {
		block := drillRunBlock(lines, svc)
		if block == "" {
			t.Fatalf("restore-drill.sh boots no %s container", svc)
		}
		for _, env := range declared[svc] {
			if !strings.Contains(block, env+"=") {
				t.Errorf("%s: drill missing declared env %s", svc, env)
			}
		}
	}
}

func readBackupScript(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// drillRunBlock extracts the docker run or create command that carries
// the service's network alias: from the alias line to the end of the
// command, marked by the >/dev/null redirect every drill command has.
func drillRunBlock(lines []string, service string) string {
	start := -1
	for i, line := range lines {
		if strings.Contains(line, "--network-alias \"$(endpoint_host "+service+")\"") {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	var b strings.Builder
	for i := start; i < len(lines); i++ {
		b.WriteString(lines[i])
		if strings.Contains(lines[i], ">/dev/null") {
			break
		}
	}
	return b.String()
}
