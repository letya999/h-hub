package main

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func packArchive(root string, out io.Writer) error {
	writer := tar.NewWriter(out)
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == root {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return fmt.Errorf("relative backup entry: %w", err)
		}
		return packMember(writer, name, filepath.ToSlash(rel), entry)
	})
	return errors.Join(err, writer.Close())
}

func packMember(writer *tar.Writer, name, rel string, entry fs.DirEntry) error {
	if entry.IsDir() {
		return nil
	}
	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported backup entry %q", rel)
	}
	if err := writer.WriteHeader(&tar.Header{Name: rel, Mode: 0o600, Size: info.Size()}); err != nil {
		return fmt.Errorf("pack backup entry: %w", err)
	}
	file, err := os.Open(name)
	if err != nil {
		return fmt.Errorf("read backup member: %w", err)
	}
	_, err = io.Copy(writer, file)
	return errors.Join(err, file.Close())
}

func unpackArchive(target string, in io.Reader) error {
	root, err := os.OpenRoot(target)
	if err != nil {
		return fmt.Errorf("open recovery directory: %w", err)
	}
	return errors.Join(extractMembers(root, in), root.Close())
}

func extractMembers(root *os.Root, stream io.Reader) error {
	reader := tar.NewReader(stream)
	for {
		member, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return finishArchive(stream)
		}
		if err != nil {
			return fmt.Errorf("read backup archive: %w", err)
		}
		if err := extractMember(root, member, reader); err != nil {
			return err
		}
	}
}

func finishArchive(stream io.Reader) error {
	n, err := io.Copy(io.Discard, stream)
	if err != nil || n != 0 {
		return fmt.Errorf("invalid end of encrypted backup: %d trailing bytes: %w", n, err)
	}
	return nil
}

func extractMember(root *os.Root, member *tar.Header, reader io.Reader) error {
	name := member.Name
	if member.Typeflag != tar.TypeReg || !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") {
		return fmt.Errorf("unsafe backup archive entry")
	}
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create backup archive entry: %w", err)
	}
	_, err = io.Copy(file, reader)
	return errors.Join(err, file.Close())
}
