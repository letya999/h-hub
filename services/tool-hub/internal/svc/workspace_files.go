package svc

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	herrors "github.com/letya999/h-hub/shared/errors"
)

func listWorkspace(root *os.Root, rel string, _ workspaceRequest) (workspaceResult, error) {
	entries, err := boundedDirectory(root, rel)
	if err != nil {
		return workspaceResult{}, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return workspaceResult{Entries: names}, nil
}

func boundedDirectory(root *os.Root, rel string) ([]os.DirEntry, error) {
	dir, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, workspaceIO(err)
	}
	defer dir.Close() //nolint:errcheck // no writes on the directory handle
	entries, err := dir.ReadDir(maxWorkspaceEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, workspaceIO(err)
	}
	if len(entries) > maxWorkspaceEntries {
		return nil, fileRefusal("err.workspace-entries")
	}
	return entries, nil
}

func readWorkspace(root *os.Root, rel string, _ workspaceRequest) (workspaceResult, error) {
	text, err := workspaceText(root, rel)
	return workspaceResult{Text: text}, err
}

func workspaceText(root *os.Root, rel string) (string, error) {
	data, err := readBoundedWorkspaceFile(root, rel, workspaceFileLimit{
		bytes: maxWorkspaceBytes, formatKey: "err.workspace-file", sizeKey: "err.workspace-size",
	})
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fileRefusal("err.workspace-text")
	}
	return string(data), nil
}

type workspaceFileLimit struct {
	bytes              int
	formatKey, sizeKey string
	singleLink         bool
}

func readBoundedWorkspaceFile(root *os.Root, name string, limit workspaceFileLimit) ([]byte, error) {
	if err := refuseWorkspaceLinks(root, name); err != nil {
		return nil, err
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, workspaceIO(err)
	}
	defer file.Close() //nolint:errcheck // opened read-only
	info, err := file.Stat()
	if err != nil {
		return nil, workspaceIO(err)
	}
	if !info.Mode().IsRegular() || (limit.singleLink && !singleWorkspaceLink(info)) {
		return nil, fileRefusal(limit.formatKey)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit.bytes)+1))
	if err != nil {
		return nil, workspaceIO(err)
	}
	if len(data) > limit.bytes {
		return nil, fileRefusal(limit.sizeKey)
	}
	return data, nil
}

func singleWorkspaceLink(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

func mkdirWorkspace(root *os.Root, rel string, _ workspaceRequest) (workspaceResult, error) {
	if err := root.Mkdir(rel, 0o755); err != nil {
		return workspaceResult{}, workspaceIO(err)
	}
	return workspaceResult{}, nil
}

func removeWorkspace(root *os.Root, rel string, _ workspaceRequest) (workspaceResult, error) {
	if err := root.Remove(rel); err != nil {
		return workspaceResult{}, workspaceIO(err)
	}
	return workspaceResult{}, nil
}

func replaceWorkspace(root *os.Root, rel string, req workspaceRequest) (workspaceResult, error) {
	return workspaceResult{}, atomicWorkspaceWrite(root, rel, []byte(req.Text), maxWorkspaceBytes)
}

func editWorkspace(root *os.Root, rel string, req workspaceRequest) (workspaceResult, error) {
	var out workspaceResult
	if req.Before == "" {
		return out, fileRefusal("err.workspace-edit")
	}
	old, err := workspaceText(root, rel)
	if err != nil {
		return out, err
	}
	if strings.Count(old, req.Before) != 1 {
		return out, fileRefusal("err.workspace-edit")
	}
	return out, atomicWorkspaceWrite(root, rel, []byte(strings.Replace(old, req.Before, req.Text, 1)), maxWorkspaceBytes)
}

func atomicWorkspaceWrite(root *os.Root, rel string, data []byte, limit int) (retErr error) {
	if len(data) > limit {
		return fileRefusal("err.workspace-size")
	}
	temp := path.Join(path.Dir(rel), ".hhub-write-"+rand.Text())
	file, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return workspaceIO(err)
	}
	defer func() {
		if retErr != nil {
			if err := root.Remove(temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
				retErr = errors.Join(retErr, fmt.Errorf("remove staged workspace file: %w", err))
			}
		}
	}()
	_, writeErr := file.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = file.Sync()
	}
	if err := errors.Join(writeErr, syncErr, file.Close()); err != nil {
		return workspaceIO(err)
	}
	if err := root.Rename(temp, rel); err != nil {
		return workspaceIO(err)
	}
	return nil
}

func workspaceIO(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return herrors.Wrap(herrors.CodeNotFound, "err.workspace-missing", err)
	}
	return herrors.Wrap(herrors.CodeInvalid, "err.workspace-file", err)
}

func searchWorkspace(root *os.Root, rel string, r workspaceRequest) (workspaceResult, error) {
	var out workspaceResult
	if r.Query == "" || len(r.Query) > maxWorkspaceBytes {
		return out, fileRefusal("err.invalid-arg")
	}
	search := workspaceSearch{root: root, query: r.Query}
	if err := search.scan(rel, strings.Count(r.Path, "/")+1); err != nil {
		return out, err
	}
	out.Entries = search.matches
	slices.Sort(out.Entries)
	return out, nil
}

type workspaceSearch struct {
	root    *os.Root
	query   string
	seen    int
	matches []string
}

func (s *workspaceSearch) scan(dir string, depth int) error {
	entries, err := boundedDirectory(s.root, dir)
	if err != nil {
		return err
	}
	s.seen += len(entries)
	if s.seen > maxWorkspaceEntries {
		return fileRefusal("err.workspace-entries")
	}
	if len(entries) > 0 && depth >= maxWorkspaceDepth {
		return fileRefusal("err.workspace-depth")
	}
	for _, entry := range entries {
		name := path.Join(dir, entry.Name())
		if err := s.visit(name, entry, depth); err != nil {
			return err
		}
	}
	return nil
}

func (s *workspaceSearch) visit(name string, entry os.DirEntry, depth int) error {
	if entry.IsDir() {
		return s.scan(name, depth+1)
	}
	if entry.Type()&os.ModeSymlink != 0 {
		return fileRefusal("err.workspace-symlink")
	}
	text, err := workspaceText(s.root, name)
	if err != nil {
		return err
	}
	if strings.Contains(text, s.query) {
		s.matches = append(s.matches, name)
	}
	return nil
}
