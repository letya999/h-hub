package svc

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/letya999/h-hub/shared/store"
)

var errVaultStale = errors.New("memory vault changed")

type vaultRepository struct {
	root *os.Root
	repo *git.Repository
}

// Open requires a private repository directory managed by this service.
func openVault(root *os.Root, name string) (*vaultRepository, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, fmt.Errorf("stat vault: %w", err)
	}
	if !info.IsDir() {
		return nil, errVaultDocument
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("open vault root: %w", err)
	}
	metadata, err := dir.Lstat(".git")
	if err != nil || !metadata.IsDir() {
		return nil, errors.Join(errVaultDocument, err, dir.Close())
	}
	if err := checkTree(dir); err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	repo, err := git.PlainOpen(dir.Name())
	if err != nil {
		return nil, fmt.Errorf("open vault repository: %w", errors.Join(err, dir.Close()))
	}
	return &vaultRepository{root: dir, repo: repo}, nil
}

func (v *vaultRepository) Read(head vaultHead, name string, limit int) (string, error) {
	if !validVaultPath(name) || head.Commit == "" {
		return "", errVaultDocument
	}
	commit, err := v.repo.CommitObject(plumbing.NewHash(head.Commit))
	if err != nil {
		return "", fmt.Errorf("read memory document commit: %w", err)
	}
	file, err := commit.File(name)
	if err != nil {
		return "", fmt.Errorf("lookup memory document: %w", err)
	}
	return fileContents(file, limit)
}

func createVault(root *os.Root, name string) (result *vaultRepository, retErr error) {
	tmp := ".new-vault-" + rand.Text()
	if err := root.Mkdir(tmp, 0700); err != nil {
		return nil, fmt.Errorf("prepare vault repository: %w", err)
	}
	defer func() {
		if err := root.RemoveAll(tmp); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("remove temporary repository: %w", err))
		}
	}()
	if _, err := git.PlainInit(path.Join(root.Name(), tmp), false); err != nil {
		return nil, fmt.Errorf("initialize vault repository: %w", err)
	}
	if err := syncTree(root, tmp); err != nil {
		return nil, err
	}
	if err := root.Rename(tmp, name); err != nil {
		return nil, fmt.Errorf("install vault repository: %w", err)
	}
	if err := store.SyncDirectory(root, "."); err != nil {
		return nil, fmt.Errorf("sync parent of vault repository: %w", err)
	}
	return openVault(root, name)
}

func (v *vaultRepository) Close() error {
	if err := v.root.Close(); err != nil {
		return fmt.Errorf("close vault: %w", err)
	}
	return nil
}

type vaultHead struct {
	Commit    string
	Operation string
}

func (v *vaultRepository) Head() (vaultHead, error) {
	ref, err := v.repo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return vaultHead{}, nil
	}
	if err != nil {
		return vaultHead{}, fmt.Errorf("read vault HEAD: %w", err)
	}
	commit, err := v.repo.CommitObject(ref.Hash())
	if err != nil {
		return vaultHead{}, fmt.Errorf("read vault commit: %w", err)
	}
	_, op, _ := strings.Cut(commit.Message, "\n\nOp-Id: ")
	return vaultHead{Commit: ref.Hash().String(), Operation: strings.TrimSuffix(op, "\n")}, nil
}

func (v *vaultRepository) Files(head vaultHead, budget vaultBudget) (map[string]string, error) {
	files := map[string]string{}
	if !budget.valid() {
		return nil, fs.ErrInvalid
	}
	if head.Commit == "" {
		return files, nil
	}
	commit, err := v.repo.CommitObject(plumbing.NewHash(head.Commit))
	if err != nil {
		return nil, fmt.Errorf("read vault snapshot: %w", err)
	}
	iter, err := commit.Files()
	if err != nil {
		return nil, fmt.Errorf("read vault tree: %w", err)
	}
	var used vaultUsage
	err = iter.ForEach(func(f *object.File) error {
		if !validVaultPath(f.Name) {
			return errVaultDocument
		}
		raw, err := fileContents(f, budget.File)
		if err != nil {
			return err
		}
		if err := used.add(budget, f.Name, len(raw)); err != nil {
			return err
		}
		files[f.Name] = raw
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read vault documents: %w", err)
	}
	return files, nil
}

func fileContents(f *object.File, limit int) (string, error) {
	if f.Mode != filemode.Regular {
		return "", errVaultDocument
	}
	if f.Size > int64(limit) {
		return "", errVaultBudget
	}
	raw, err := f.Contents()
	if err != nil {
		return "", fmt.Errorf("read vault document: %w", err)
	}
	if _, err := parseVaultFile(raw); err != nil {
		return "", err
	}
	return raw, nil
}

type vaultEdit struct {
	Path, Base, Body string
}

type vaultOperation struct {
	ID    string
	At    time.Time
	Edits []vaultEdit
}

func (v *vaultRepository) Apply(op vaultOperation, budget vaultBudget) (vaultHead, error) {
	if len(op.Edits) == 0 || op.At.IsZero() {
		return vaultHead{}, errVaultDocument
	}
	if err := checkTree(v.root); err != nil {
		return vaultHead{}, err
	}
	head, err := v.Head()
	if err != nil {
		return vaultHead{}, err
	}
	if head.Operation == op.ID {
		return head, syncTree(v.root, ".")
	}
	files, err := v.Files(head, vaultReadBudget)
	if err != nil {
		return vaultHead{}, err
	}
	if err := applyEdits(files, op.Edits, budget); err != nil {
		return vaultHead{}, err
	}
	return v.commit(head, op)
}

func (v *vaultRepository) commit(head vaultHead, op vaultOperation) (vaultHead, error) {
	work, err := v.worktree(head)
	if err != nil {
		return vaultHead{}, err
	}
	for _, edit := range op.Edits {
		if vaultBlob(edit.Body) == edit.Base {
			continue
		}
		if err := v.stage(work, edit); err != nil {
			return vaultHead{}, err
		}
	}
	author := &object.Signature{Name: "memory-hub", Email: "memory-hub@localhost", When: op.At.UTC()}
	hash, err := work.Commit("Apply memory operation\n\nOp-Id: "+op.ID+"\n", &git.CommitOptions{Author: author, AllowEmptyCommits: true})
	if err != nil {
		return vaultHead{}, fmt.Errorf("commit vault operation: %w", err)
	}
	return vaultHead{Commit: hash.String(), Operation: op.ID}, syncTree(v.root, ".")
}

func applyEdits(files map[string]string, edits []vaultEdit, budget vaultBudget) error {
	for _, edit := range edits {
		if !validVaultPath(edit.Path) {
			return errVaultDocument
		}
		if vaultBlob(files[edit.Path]) != edit.Base {
			return errVaultStale
		}
		if edit.Body == "" {
			delete(files, edit.Path)
			continue
		}
		if _, err := parseVaultFile(edit.Body); err != nil {
			return err
		}
		files[edit.Path] = edit.Body
	}
	return budget.Check(files)
}

func vaultBlob(body string) string {
	if body == "" {
		return ""
	}
	return plumbing.ComputeHash(plumbing.BlobObject, []byte(body)).String()
}

func (v *vaultRepository) worktree(head vaultHead) (*git.Worktree, error) {
	work, err := v.repo.Worktree()
	if err != nil {
		return nil, fmt.Errorf("open vault worktree: %w", err)
	}
	if head.Commit == "" {
		if err := v.repo.Storer.SetIndex(&index.Index{Version: 2}); err != nil {
			return nil, fmt.Errorf("reset empty vault index: %w", err)
		}
	} else if err := work.Reset(&git.ResetOptions{Commit: plumbing.NewHash(head.Commit), Mode: git.HardReset}); err != nil {
		return nil, fmt.Errorf("reset vault to committed state: %w", err)
	}
	if err := work.Clean(&git.CleanOptions{Dir: true}); err != nil {
		return nil, fmt.Errorf("clear pending vault files: %w", err)
	}
	return work, nil
}

func (v *vaultRepository) stage(w *git.Worktree, edit vaultEdit) error {
	if edit.Body == "" {
		if _, err := w.Remove(edit.Path); err != nil {
			return fmt.Errorf("stage deleted memory document: %w", err)
		}
		return nil
	}
	if err := v.root.MkdirAll(path.Dir(edit.Path), 0700); err != nil {
		return fmt.Errorf("create memory section: %w", err)
	}
	if err := store.WriteAtomicFile(v.root, edit.Path, []byte(edit.Body), 0600); err != nil {
		return fmt.Errorf("write memory document: %w", err)
	}
	if _, err := w.Add(edit.Path); err != nil {
		return fmt.Errorf("stage memory document: %w", err)
	}
	return nil
}

func syncTree(root *os.Root, name string) error {
	var dirs []string
	err := fs.WalkDir(root.FS(), name, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if !d.Type().IsRegular() {
			return errVaultDocument
		}
		return store.SyncDirectory(root, p)
	})
	if err != nil {
		return fmt.Errorf("sync vault files: %w", err)
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := store.SyncDirectory(root, dirs[i]); err != nil {
			return fmt.Errorf("sync vault directory: %w", err)
		}
	}
	return nil
}

func checkTree(root *os.Root) error {
	err := fs.WalkDir(root.FS(), ".", func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return errVaultDocument
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("validate vault paths: %w", err)
	}
	return nil
}
