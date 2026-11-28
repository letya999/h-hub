//go:build hhube2e

package lifecycle

import (
	"os"
	"strings"
	"testing"

	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestWorkspaceArchivePreservesTreeAndRefusesPartialRestore(t *testing.T) {
	t.Parallel()
	pin, err := os.ReadFile("/src/deploy/hermes-image.ref")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("/src/tools/backup/workspace-archive.py")
	if err != nil {
		t.Fatal(err)
	}
	DockerOutput(t, "run", "--rm", "--network", "none", "--user", "0:0",
		"--cap-drop", "ALL", "--cap-add", "DAC_OVERRIDE", "--cap-add", "CHOWN", "--cap-add", "FOWNER",
		"--security-opt", "no-new-privileges", "--entrypoint", "/opt/hermes/.venv/bin/python",
		strings.TrimSpace(string(pin)), "-c", workspaceArchiveRoundTrip, string(source))
}

const workspaceArchiveRoundTrip = `
import io, os, stat, subprocess, sys, tarfile, tempfile
from pathlib import Path

def call(mode, directory, payload=None, succeeds=True):
    code = ('import sys; scope = {"__name__": "archive"}; exec(sys.argv[1], scope); '
            'scope[sys.argv[2]](scope["Path"](sys.argv[3]))')
    result = subprocess.run([sys.executable, "-c", code, sys.argv[1], mode, str(directory)],
                            input=payload, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    assert (result.returncode == 0) == succeeds, result.stderr.decode()
    return result.stdout

with tempfile.TemporaryDirectory() as base:
    source, destination, partial, empty = [Path(base) / name for name in ("source", "dest", "partial", "empty")]
    for directory in source, destination, partial, empty:
        directory.mkdir()
    files = source / "workspaces" / "space-1" / "files"
    files.mkdir(parents=True)
    (files / "empty-dir").mkdir()
    (files / "data").write_bytes(bytes(range(256)))
    os.chown(files / "data", 65534, 65534)
    (files / "data").chmod(0o640)
    os.utime(files / "data", ns=(10000000001, 10000000001))
    os.link(files / "data", files / "same-inode")
    (files / "link").symlink_to("/some/absolute/path")
    (source / "render-should-not-be-copied").write_text("rendered")
    archive = call("capture", source)
    call("restore", destination, archive)
    restored = destination / "workspaces" / "space-1" / "files"
    assert (restored / "data").read_bytes() == bytes(range(256))
    metadata = (restored / "data").stat()
    assert (metadata.st_uid, metadata.st_gid, stat.S_IMODE(metadata.st_mode)) == (65534, 65534, 0o640)
    assert metadata.st_mtime_ns == 10000000001
    assert (restored / "same-inode").stat().st_ino == metadata.st_ino
    assert os.readlink(restored / "link") == "/some/absolute/path"
    assert (restored / "empty-dir").is_dir()
    assert not (destination / "render-should-not-be-copied").exists()
    expected = call("manifest", source)
    assert expected == call("manifest", destination)
    call("restore", destination, archive, succeeds=False)
    assert expected == call("manifest", destination)
    call("restore", partial, archive[:-4], succeeds=False)
    assert list(partial.iterdir()) == [], "partial restore was visible"
    invalid = io.BytesIO()
    with tarfile.open(fileobj=invalid, mode="w:gz") as writer:
        root = tarfile.TarInfo("workspaces")
        root.type = tarfile.DIRTYPE
        writer.addfile(root)
        writer.addfile(tarfile.TarInfo("workspaces/missing-parent/file"))
    call("restore", partial, invalid.getvalue(), succeeds=False)
    assert list(partial.iterdir()) == [], "invalid archive was published"
    os.mkfifo(files / "special")
    call("capture", source, succeeds=False)
    (files / "special").unlink()
    call("restore", partial, call("capture", empty))
    assert (partial / "workspaces").is_dir()
    assert call("manifest", partial) == call("manifest", empty)

    projections = Path(base) / "projections"
    projections.mkdir()
    skills = files.parent / "skills" / "notes"
    skills.mkdir(parents=True)
    files.parent.chmod(0o751)
    (skills / "SKILL.md").write_text("verified")
    (files.parent / ".hhub-skill-workers").mkdir()
    (source / "workspaces" / "space-files-only" / "files").mkdir(parents=True)
    assert call("projection_target", projections) == b"empty\n"
    projected = call("projection_manifest", source)
    skill_archive = call("projection_capture", source)
    call("projection_restore", projections, skill_archive)
    assert call("projection_target", projections) == b"present\n"
    assert projected == call("manifest", projections)
    space = projections / "workspaces" / "space-1"
    assert (space / "skills" / "notes" / "SKILL.md").read_text() == "verified"
    assert stat.S_IMODE(space.stat().st_mode) == 0o751
    assert not (space / "files").exists()
    assert not (space / ".hhub-skill-workers").exists()
    assert not (space.parent / "space-files-only").exists()
    user, swapped = Path(base) / "user", Path(base) / "swapped"
    user.mkdir()
    swapped.mkdir()
    (files / "skills").mkdir()
    (files / "skills" / "owned").write_text("nested user data")
    user_archive = call("user_capture", source)
    call("user_restore", user, user_archive)
    user_space = user / "workspaces" / "space-1"
    assert (user_space / "files" / "skills" / "owned").read_text() == "nested user data"
    assert not (user_space / "skills").exists()
    assert not (user_space / ".hhub-skill-workers").exists()
    call("user_restore", swapped, skill_archive, succeeds=False)
    call("projection_restore", swapped, user_archive, succeeds=False)
    assert list(swapped.iterdir()) == []
    call("user_restore", swapped, call("user_capture", empty))
    assert list((swapped / "workspaces").iterdir()) == []
    (projections / "unexpected").touch()
    call("projection_target", projections, succeeds=False)
    marker = source / ".hhub-skill-projections-migrated"
    marker.symlink_to(files / "data")
    call("projection_mark", source, succeeds=False)
    marker.unlink()
    call("projection_mark", source)
    first = marker.lstat()
    call("projection_mark", source)
    assert stat.S_ISREG(first.st_mode) and os.path.samestat(first, marker.lstat())
`
