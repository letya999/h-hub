package svc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

const skillRevisionMarker = ".hhub-revision"

// skillTreeDigest preserves the released byte identity of every path and its complete data.
func skillTreeDigest(tree map[string][]byte) (string, error) {
	raw, err := json.Marshal(tree)
	if err != nil {
		return "", fmt.Errorf("encode skill file tree: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func openSkillSpace(volume, space string, create bool) (*os.Root, error) {
	if !sv1.ValidWorkspaceSpace(space) {
		return nil, fmt.Errorf("invalid skill space %q", space)
	}
	root, err := os.OpenRoot(volume)
	if err != nil {
		return nil, fmt.Errorf("open skill volume: %w", err)
	}
	defer root.Close() //nolint:errcheck // child owns its directory handle
	subdir := path.Join(sv1.WorkspaceSubtree, space)
	dir, err := openDirectory(root, subdir)
	if !create || !errors.Is(err, fs.ErrNotExist) {
		return dir, err
	}
	if err := root.MkdirAll(subdir, 0o755); err != nil {
		return nil, fmt.Errorf("create skill space: %w", err)
	}
	if err := syncDirectory(root, sv1.WorkspaceSubtree); err != nil {
		return nil, err
	}
	if err := syncDirectory(root, "."); err != nil {
		return nil, err
	}
	return openDirectory(root, subdir)
}

func readSkillRevisionFiles(root *os.Root, revision string) (map[string][]byte, error) {
	if !thv1.ValidSkillRevision(revision) {
		return nil, fmt.Errorf("invalid skill revision %q", revision)
	}
	return readTree(root, path.Join(thv1.SkillRevisionDirectory, revision), revision)
}

func readTree(root *os.Root, dir, revision string) (map[string][]byte, error) {
	folder, err := openDirectory(root, dir)
	if err != nil {
		return nil, err
	}
	defer folder.Close() //nolint:errcheck // read-only directory
	marker, err := readBoundedWorkspaceFile(folder, skillRevisionMarker, workspaceFileLimit{
		bytes: len(revision), formatKey: "err.skill-format", sizeKey: "err.skill-limit",
	})
	if err != nil {
		return nil, fmt.Errorf("read marker for %s: %w", revision, err)
	}
	if string(marker) != revision {
		return nil, fmt.Errorf("invalid marker for %s", revision)
	}
	tree, err := readSkillTree(folder, true)
	if err != nil {
		return nil, fmt.Errorf("read revision %s: %w", revision, err)
	}
	digest, err := skillTreeDigest(tree)
	if err != nil {
		return nil, err
	}
	if digest != revision {
		return nil, fmt.Errorf("file list or contents differ for revision %s", revision)
	}
	return tree, nil
}

func openDirectory(root *os.Root, dir string) (*os.Root, error) {
	var prefix string
	for part := range strings.SplitSeq(dir, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if err != nil {
			return nil, fmt.Errorf("check skill directory %s: %w", prefix, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("skill directory %s is not a regular directory", prefix)
		}
	}
	out, err := root.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open skill directory %s: %w", dir, err)
	}
	return out, nil
}

func saveSkillRevisionFiles(root *os.Root, revision string, tree map[string][]byte) error {
	digest, err := skillTreeDigest(tree)
	if err != nil {
		return err
	}
	if digest != revision {
		return fmt.Errorf("database skill tree differs from revision %s", revision)
	}
	_, err = root.Lstat(path.Join(thv1.SkillRevisionDirectory, revision))
	if err == nil {
		if _, err := readSkillRevisionFiles(root, revision); err != nil {
			return err
		}
		return errors.Join(syncDirectory(root, thv1.SkillRevisionDirectory), syncDirectory(root, "."))
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect stored revision %s: %w", revision, err)
	}
	if err := root.MkdirAll(thv1.SkillRevisionDirectory, 0o755); err != nil {
		return fmt.Errorf("create revision directory: %w", err)
	}
	dir, err := openDirectory(root, thv1.SkillRevisionDirectory)
	if err != nil {
		return err
	}
	defer dir.Close() //nolint:errcheck // publication below syncs the parent
	return errors.Join(stageRevision(dir, revision, tree), syncDirectory(root, "."))
}

func stageRevision(dir *os.Root, revision string, tree map[string][]byte) (retErr error) {
	stage := ".hhub-stage-" + rand.Text()
	defer func() {
		if err := dir.RemoveAll(stage); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("clean skill staging directory: %w", err))
		}
	}()
	if err := writeRevision(dir, stage, tree, revision); err != nil {
		return err
	}
	if _, err := readTree(dir, stage, revision); err != nil {
		return err
	}
	if err := dir.Rename(stage, revision); err != nil {
		if !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) {
			return fmt.Errorf("publish immutable revision %s: %w", revision, err)
		}
		if _, err := readTree(dir, revision, revision); err != nil {
			return err
		}
	}
	if err := syncDirectory(dir, "."); err != nil {
		return err
	}
	return nil
}

func writeRevision(root *os.Root, stage string, tree map[string][]byte, revision string) error {
	if err := root.Mkdir(stage, 0o755); err != nil {
		return fmt.Errorf("stage skill revision: %w", err)
	}
	for p, data := range tree {
		if !thv1.ValidSkillPath(p) {
			return fmt.Errorf("invalid revision path %q", p)
		}
		if err := writeFile(root, path.Join(stage, p), data); err != nil {
			return err
		}
	}
	if err := writeFile(root, path.Join(stage, skillRevisionMarker), []byte(revision)); err != nil {
		return err
	}
	if err := fs.WalkDir(root.FS(), stage, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return syncDirectory(root, p)
		}
		return err
	}); err != nil {
		return fmt.Errorf("sync staged revision: %w", err)
	}
	return nil
}

func writeFile(root *os.Root, target string, data []byte) error {
	if err := root.MkdirAll(path.Dir(target), 0o755); err != nil {
		return fmt.Errorf("make skill resource parent: %w", err)
	}
	f, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o444)
	if err != nil {
		return fmt.Errorf("create immutable skill file: %w", err)
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("persist immutable skill file: %w", err)
	}
	return nil
}

func syncDirectory(root *os.Root, dir string) error {
	f, err := root.Open(dir)
	if err != nil {
		return fmt.Errorf("open revision directory for sync: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("sync revision directory: %w", err)
	}
	return nil
}

// linkSkillRevisionView creates a runtime view sharing file inodes with its validated revision.
func linkSkillRevisionView(root *os.Root, view, revision string) error {
	tree, err := readSkillRevisionFiles(root, revision)
	if err != nil {
		return err
	}
	paths := append(slices.Sorted(maps.Keys(tree)), skillRevisionMarker)
	for _, p := range paths {
		target := path.Join(view, p)
		if err := root.MkdirAll(path.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create skill view: %w", err)
		}
		source := path.Join(thv1.SkillRevisionDirectory, revision, p)
		if err := root.Link(source, target); err != nil {
			return fmt.Errorf("link skill view: %w", err)
		}
	}
	return nil
}
