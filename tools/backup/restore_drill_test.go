package backup

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/letya999/h-hub/internal/descriptor"
)

// A spec compiled by current code renders tool_url, so the restored
// runtime dials tool-hub on every turn; without a drill container the
// projection call fails and the restore probe turns refuse. The drill
// must carry every service a rendered config can name.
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
	if strings.Contains(spawn, projectionMount) || strings.Contains(spawn, workspaceMount) {
		t.Fatalf("spawn-controller restore mounts: %q", spawn)
	}
	if !strings.Contains(toolHub, workspaceMount) || !strings.Contains(toolHub, projectionMount) {
		t.Fatalf("tool-hub restore mounts: %q", toolHub)
	}
	split := strings.Index(script, `sh /src/tools/upgrade/skill-projections-transfer.sh "$workspace" "$projections"`)
	boot := strings.Index(script, `--name "$toolhub" --network "$net"`)
	if split < 0 || boot < 0 || split >= boot {
		t.Fatal("co-stored projections must be transferred before tool-hub starts")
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
		"2) verify_backup_member skill-projections.tar.gz",
		"3) verify_backup_member skill-revisions.tar.gz",
		`workspace_archive user-restore "$workspace" < "$dir/workspace.tar.gz"`,
		`workspace_archive projection-restore "$projections" < "$dir/skill-projections.tar.gz"`,
	} {
		if !strings.Contains(restore, want) {
			t.Fatalf("restore-drill.sh missing %q", want)
		}
	}
}

func TestRestoreDrillVerifiesDumpsAndCompletesOfflineRegistryCutover(t *testing.T) {
	t.Parallel()
	script := readBackupScript(t, "restore-drill.sh")
	last := -1
	for _, step := range []string{
		`verify_backup_member "db/$db.dump"`,
		`pg_restore -U postgres`,
		`workspace_archive projection-restore "$projections"`,
		`--entrypoint /src/skill-transfer "hhub-dev@$(cat /src/deploy/dev-image.ref)" cutover`,
		`test "$(docker inspect -f '{{.State.ExitCode}}' "$registry_tool")" = 0`,
		`skill-files "$skill_file_mode"`,
		`--name "$spawn" --network "$net"`,
		`--name "$toolhub" --network "$net"`,
	} {
		index := strings.Index(script, step)
		if index <= last {
			t.Fatalf("missing or out-of-order restore step %q", step)
		}
		last = index
	}
}

// A drilled service boots a current image whose config refuses
// startup when a required env is missing; because the drill runs
// containers with -d --rm the dead container erases itself and the
// readiness loop fails with "No such container", far from the cause.
// Every env key the descriptor declares for a drilled service must
// reach its docker run block. identity-hub is exempt on purpose: it
// boots the N-1 image with the previous release's requirements.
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

func scriptContents(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
