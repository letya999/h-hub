package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"syscall"
)

// OpenDirectory opens a descendant directory only after refusing symlinks.
func OpenDirectory(root *os.Root, dir string) (*os.Root, error) {
	var prefix string
	for part := range strings.SplitSeq(dir, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if err != nil {
			return nil, fmt.Errorf("check directory %s: %w", prefix, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("directory %s is not a regular directory", prefix)
		}
	}
	out, err := root.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open directory %s: %w", dir, err)
	}
	return out, nil
}

// PublishDirectory writes and verifies a staging directory before publishing it.
func PublishDirectory(dir *os.Root, revision string, write, verify func(string) error) (retErr error) {
	stage := ".hhub-stage-" + rand.Text()
	defer func() {
		if err := dir.RemoveAll(stage); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("clean staging directory: %w", err))
		}
	}()
	if err := write(stage); err != nil {
		return err
	}
	if err := verify(stage); err != nil {
		return err
	}
	if err := dir.Rename(stage, revision); err != nil {
		if !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) {
			return fmt.Errorf("publish immutable revision %s: %w", revision, err)
		}
		if err := verify(revision); err != nil {
			return err
		}
	}
	if err := SyncDirectory(dir, "."); err != nil {
		return fmt.Errorf("sync revision parent: %w", err)
	}
	return nil
}
