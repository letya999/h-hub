//go:build hhube2e

package lifecycle

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestWorkspaceStorageTransfer(t *testing.T) {
	t.Parallel()
	render := "hhub-transfer-render-" + Nonce
	workspace := "hhub-transfer-workspace-" + Nonce
	DockerOutput(t, "volume", "create", render)
	DockerOutput(t, "volume", "create", workspace)
	t.Cleanup(func() { DockerOutput(t, "volume", "rm", render, workspace) })
	pin, err := os.ReadFile("/src/deploy/dev-image.ref")
	if err != nil {
		t.Fatal(err)
	}
	image := "hhub-dev@" + strings.TrimSpace(string(pin))
	useWorkspaceVolume(t, image, render, `
		mkdir -p /data/workspaces/space-transfer/files /data/space-transfer/digest
		printf keep > /data/workspaces/space-transfer/files/kept.txt
		ln -s kept.txt /data/workspaces/space-transfer/files/link
		printf rendered > /data/space-transfer/digest/config.json`)
	writer := strings.TrimSpace(string(DockerOutput(t, "run", "-d", "--rm", "--network", "none",
		"-v", render+":/data", "--entrypoint", "/bin/sh", image, "-c", "exec tail -f /dev/null")))
	t.Cleanup(func() {
		if writer != "" {
			DockerOutput(t, "stop", "--time", "1", writer)
		}
	})
	transferWorkspace(t, "forward", render, workspace, "stop all containers mounting")
	DockerOutput(t, "stop", "--time", "1", writer)
	writer = ""

	transferWorkspace(t, "forward", render, workspace, "")
	checkWorkspaceTransfer(t, image, render, workspace)
	transferWorkspace(t, "rollback", render, workspace, "")
	useWorkspaceVolume(t, image, workspace, "test ! -e /data/workspaces && test ! -e /data/.hhub-workspace-migrated")
	useWorkspaceVolume(t, image, render, `test "$(cat /data/workspaces/space-transfer/files/kept.txt)" = keep
		printf after-rollback > /data/workspaces/space-transfer/files/new.txt`)
	transferWorkspace(t, "forward", render, workspace, "")
	useWorkspaceVolume(t, image, workspace, `test "$(cat /data/workspaces/space-transfer/files/new.txt)" = after-rollback
		printf after-migration > /data/workspaces/space-transfer/files/kept.txt`)
	transferWorkspace(t, "rollback", render, workspace, "workspace copies differ")
	useWorkspaceVolume(t, image, workspace, `test "$(cat /data/workspaces/space-transfer/files/kept.txt)" = after-migration`)
	useWorkspaceVolume(t, image, render, `test "$(cat /data/workspaces/space-transfer/files/kept.txt)" = keep`)
}

func checkWorkspaceTransfer(t *testing.T, image, render, workspace string) {
	t.Helper()
	useWorkspaceVolume(t, image, workspace, `
		test -f /data/.hhub-workspace-migrated
		test "$(cat /data/workspaces/space-transfer/files/kept.txt)" = keep
		test "$(readlink /data/workspaces/space-transfer/files/link)" = kept.txt
		test ! -e /data/space-transfer/digest/config.json`)
	useWorkspaceVolume(t, image, render, `test "$(cat /data/space-transfer/digest/config.json)" = rendered`)
}

func useWorkspaceVolume(t *testing.T, image, volume, script string) {
	t.Helper()
	DockerOutput(t, "run", "--rm", "--network", "none", "-v", volume+":/data",
		"--entrypoint", "/bin/sh", image, "-eu", "-c", script)
}

func transferWorkspace(t *testing.T, mode, render, workspace, refusal string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", "/src/tools/upgrade/workspace-transfer.sh", mode, render, workspace)
	out, err := cmd.CombinedOutput()
	if refusal != "" {
		if err == nil || !strings.Contains(string(out), refusal) {
			t.Fatalf("%s: expected refusal %q, got %v: %s", mode, refusal, err, out)
		}
		return
	}
	if err != nil {
		t.Fatalf("%s: %v: %s", mode, err, out)
	}
}
