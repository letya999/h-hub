package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"syscall"
)

var (
	ErrFileKind = errors.New("expected a regular file")
	ErrFileSize = errors.New("file exceeds its byte limit")
)

// ReadOptionalBoundedFile reads an installation file if present.
func ReadOptionalBoundedFile(dir, name string, limit int) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open optional file directory: %w", err)
	}
	data, readErr := ReadBoundedFile(root, name, limit, false)
	if errors.Is(readErr, fs.ErrNotExist) {
		readErr = nil
	}
	return data, errors.Join(readErr, root.Close())
}

// ReadBoundedFile reads a regular file within a root and refuses leaf symlinks.
func ReadBoundedFile(root *os.Root, name string, limit int, singleLink bool) ([]byte, error) {
	named, err := root.Lstat(name)
	if err != nil {
		return nil, fmt.Errorf("stat file name: %w", err)
	}
	if !named.Mode().IsRegular() {
		return nil, ErrFileKind
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer file.Close() //nolint:errcheck // read-only descriptor
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat file: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !os.SameFile(named, info) || !info.Mode().IsRegular() || (singleLink && (!ok || stat.Nlink != 1)) {
		return nil, ErrFileKind
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}
	if len(data) > limit {
		return nil, ErrFileSize
	}
	return data, nil
}

// WriteNewFile durably writes a regular, exclusive file within a root.
func WriteNewFile(root *os.Root, name string, data []byte, mode fs.FileMode) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return fmt.Errorf("persist file: %w", errors.Join(err, root.Remove(name)))
	}
	return nil
}

// WriteAtomicFile installs a fully written file using a same-directory rename.
func WriteAtomicFile(root *os.Root, name string, data []byte, mode fs.FileMode) (retErr error) {
	dir := path.Dir(name)
	stage := path.Join(dir, ".hhub-write-"+rand.Text())
	if err := WriteNewFile(root, stage, data, mode); err != nil {
		return err
	}
	defer func() {
		if err := root.Remove(stage); err != nil && !errors.Is(err, fs.ErrNotExist) {
			retErr = errors.Join(retErr, fmt.Errorf("remove staged file: %w", err))
		}
	}()
	if err := root.Rename(stage, name); err != nil {
		return fmt.Errorf("rename staged file: %w", err)
	}
	return SyncDirectory(root, dir)
}

// SyncDirectory commits directory metadata after a rename.
func SyncDirectory(root *os.Root, dir string) error {
	f, err := root.Open(dir)
	if err != nil {
		return fmt.Errorf("open directory for sync: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("persist directory: %w", err)
	}
	return nil
}
