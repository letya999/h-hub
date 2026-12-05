package workspacefs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/store"
)

const (
	maxWorkspaceBytes   = 64 << 10
	maxWorkspaceEntries = 256
	maxWorkspaceDepth   = 16
	maxWorkspacePath    = 1024
)

type Arguments struct {
	Path   string `json:"path"`
	Text   string `json:"text"`
	Before string `json:"before"`
	Query  string `json:"query"`
}

type Result struct {
	Entries []string `json:"entries,omitempty"`
	Text    string   `json:"text,omitempty"`
	OK      bool     `json:"ok"`
}

type Action struct {
	Write bool
	run   func(*os.Root, string, Arguments) (Result, error)
}

var actions = map[string]Action{
	"list":   {run: listWorkspace},
	"read":   {run: readWorkspace},
	"search": {run: searchWorkspace},
	"write":  {Write: true, run: replaceWorkspace},
	"edit":   {Write: true, run: editWorkspace},
	"mkdir":  {Write: true, run: mkdirWorkspace},
	"remove": {Write: true, run: removeWorkspace},
}

func Lookup(operation string) (Action, bool) {
	action, ok := actions[operation]
	return action, ok
}

func (action Action) Apply(space *os.Root, node, rel string, req Arguments) (Result, error) {
	var out Result
	root, err := OpenNode(space, strings.TrimPrefix(node, "/"))
	if err != nil {
		return out, err
	}
	defer root.Close() //nolint:errcheck // directory handle
	if err := RefuseLinks(root, rel); err != nil {
		return out, err
	}
	out, err = action.run(root, rel, req)
	if err == nil {
		out.OK = true
	}
	return out, err
}

func OpenNode(root *os.Root, node string) (*os.Root, error) {
	if err := RefuseLinks(root, node); err != nil {
		return nil, err
	}
	child, err := root.OpenRoot(node)
	if err != nil {
		return nil, IOError(err)
	}
	return child, nil
}

func CheckPath(input string) error {
	if strings.HasPrefix(input, "/") {
		return fileRefusal("err.workspace-absolute")
	}
	if input == "." || !fs.ValidPath(input) || strings.ContainsAny(input, "\\\x00:") {
		return fileRefusal("err.workspace-path")
	}
	if len(input) > maxWorkspacePath || strings.Count(input, "/") >= maxWorkspaceDepth {
		return fileRefusal("err.workspace-depth")
	}
	return nil
}

func RefuseLinks(root *os.Root, name string) error {
	var prefix string
	for _, part := range strings.Split(name, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return IOError(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fileRefusal("err.workspace-symlink")
		}
	}
	return nil
}

func fileRefusal(key string) error {
	return herrors.New(herrors.CodeInvalid, key)
}

func listWorkspace(root *os.Root, rel string, _ Arguments) (Result, error) {
	entries, err := BoundedDirectory(root, rel)
	if err != nil {
		return Result{}, err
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
	return Result{Entries: names}, nil
}

func BoundedDirectory(root *os.Root, rel string) ([]os.DirEntry, error) {
	dir, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, IOError(err)
	}
	defer dir.Close() //nolint:errcheck // no writes on the directory handle
	entries, err := dir.ReadDir(maxWorkspaceEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, IOError(err)
	}
	if len(entries) > maxWorkspaceEntries {
		return nil, fileRefusal("err.workspace-entries")
	}
	return entries, nil
}

func readWorkspace(root *os.Root, rel string, _ Arguments) (Result, error) {
	text, err := workspaceText(root, rel)
	return Result{Text: text}, err
}

func workspaceText(root *os.Root, rel string) (string, error) {
	data, err := ReadBoundedFile(root, rel, FileLimit{
		Bytes: maxWorkspaceBytes, FormatKey: "err.workspace-file", SizeKey: "err.workspace-size",
	})
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fileRefusal("err.workspace-text")
	}
	return string(data), nil
}

type FileLimit struct {
	Bytes              int
	FormatKey, SizeKey string
	SingleLink         bool
}

func ReadBoundedFile(root *os.Root, name string, limit FileLimit) ([]byte, error) {
	if err := RefuseLinks(root, name); err != nil {
		return nil, err
	}
	data, err := store.ReadBoundedFile(root, name, limit.Bytes, limit.SingleLink)
	switch {
	case errors.Is(err, store.ErrFileKind):
		return nil, fileRefusal(limit.FormatKey)
	case errors.Is(err, store.ErrFileSize):
		return nil, fileRefusal(limit.SizeKey)
	case err != nil:
		return nil, IOError(err)
	}
	return data, nil
}

func mkdirWorkspace(root *os.Root, rel string, _ Arguments) (Result, error) {
	if err := root.Mkdir(rel, 0o755); err != nil {
		return Result{}, IOError(err)
	}
	return Result{}, nil
}

func removeWorkspace(root *os.Root, rel string, _ Arguments) (Result, error) {
	if err := root.Remove(rel); err != nil {
		return Result{}, IOError(err)
	}
	return Result{}, nil
}

func replaceWorkspace(root *os.Root, rel string, req Arguments) (Result, error) {
	return Result{}, AtomicWrite(root, rel, []byte(req.Text), maxWorkspaceBytes)
}

func editWorkspace(root *os.Root, rel string, req Arguments) (Result, error) {
	var out Result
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
	return out, AtomicWrite(root, rel, []byte(strings.Replace(old, req.Before, req.Text, 1)), maxWorkspaceBytes)
}

func AtomicWrite(root *os.Root, rel string, data []byte, limit int) error {
	if len(data) > limit {
		return fileRefusal("err.workspace-size")
	}
	if err := store.WriteAtomicFile(root, rel, data, 0o644); err != nil {
		return IOError(err)
	}
	return nil
}

func IOError(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return herrors.Wrap(herrors.CodeNotFound, "err.workspace-missing", err)
	}
	return herrors.Wrap(herrors.CodeInvalid, "err.workspace-file", err)
}

func searchWorkspace(root *os.Root, rel string, r Arguments) (Result, error) {
	var out Result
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
	entries, err := BoundedDirectory(s.root, dir)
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
