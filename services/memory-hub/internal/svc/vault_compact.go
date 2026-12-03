package svc

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/store"
)

type vaultSwap struct {
	live, next, retiring string
}

func erasureSwap(scope mv1.Scope) vaultSwap {
	name := vaultName(scope)
	return vaultSwap{live: name, next: ".compact-" + name, retiring: ".retiring-" + name}
}

func (v *vaultStorage) eraseHistory(p proposal, head vaultHead, at time.Time) (vaultHead, error) {
	swap := erasureSwap(p.Scope)
	snapshot, done, err := v.compactSnapshot(swap.live, head)
	if err != nil || done {
		return head, err
	}
	if err := v.prepareReplacement(swap.next, p.ID, snapshot, at); err != nil {
		return vaultHead{}, err
	}
	if err := v.root.Rename(swap.live, swap.retiring); err != nil {
		return vaultHead{}, fmt.Errorf("retire Git history: %w", err)
	}
	if err := store.SyncDirectory(v.root, "."); err != nil {
		return vaultHead{}, fmt.Errorf("sync the pending vault swap: %w", err)
	}
	return v.completeSwap(swap, p.ID)
}

func (v *vaultStorage) compactSnapshot(name string, head vaultHead) (_ map[string]string, compacted bool, retErr error) {
	repo, err := openVault(v.root, name)
	if err != nil {
		return nil, false, err
	}
	defer func() { retErr = errors.Join(retErr, repo.Close()) }()
	commit, err := repo.repo.CommitObject(plumbing.NewHash(head.Commit))
	if err != nil {
		return nil, false, fmt.Errorf("read erasure head: %w", err)
	}
	if len(commit.ParentHashes) == 0 {
		return nil, true, nil
	}
	files, err := repo.Files(head, vaultReadBudget)
	return files, false, err
}

func (v *vaultStorage) prepareReplacement(name, operation string, files map[string]string, at time.Time) (retErr error) {
	repo, err := openVault(v.root, name)
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errVaultDocument) {
		repo, err = createVault(v.root, name)
	}
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, repo.Close()) }()
	head, err := repo.Head()
	if err != nil {
		return err
	}
	if head.Operation == operation {
		return syncTree(repo.root, ".")
	}
	if head.Commit != "" {
		return errVaultStale
	}
	edits := make([]vaultEdit, 0, len(files))
	for path, body := range files {
		edits = append(edits, vaultEdit{Path: path, Body: body})
	}
	slices.SortFunc(edits, func(a, b vaultEdit) int { return strings.Compare(a.Path, b.Path) })
	_, err = repo.commit(vaultHead{}, vaultOperation{ID: operation, At: at, Edits: edits})
	return err
}

func (v *vaultStorage) recoverErasure(p proposal) (vaultHead, error) {
	swap := erasureSwap(p.Scope)
	info, err := v.root.Lstat(swap.retiring)
	if errors.Is(err, fs.ErrNotExist) {
		return vaultHead{}, nil
	}
	if err != nil || !info.IsDir() {
		return vaultHead{}, errors.Join(errVaultDocument, err)
	}
	return v.completeSwap(swap, p.ID)
}

func (v *vaultStorage) completeSwap(swap vaultSwap, operation string) (vaultHead, error) {
	if _, err := v.root.Lstat(swap.live); errors.Is(err, fs.ErrNotExist) {
		if _, err := v.replacementHead(swap.next, operation); err != nil {
			return vaultHead{}, err
		}
		if err := v.root.Rename(swap.next, swap.live); err != nil {
			return vaultHead{}, fmt.Errorf("activate compacted vault: %w", err)
		}
	} else if err != nil {
		return vaultHead{}, fmt.Errorf("stat live vault during compaction: %w", err)
	}
	head, err := v.replacementHead(swap.live, operation)
	if err != nil {
		return vaultHead{}, err
	}
	if err := store.SyncDirectory(v.root, "."); err != nil {
		return vaultHead{}, fmt.Errorf("sync vault swap: %w", err)
	}
	if err := v.root.RemoveAll(swap.retiring); err != nil {
		return vaultHead{}, fmt.Errorf("delete retired vault: %w", err)
	}
	if err := store.SyncDirectory(v.root, "."); err != nil {
		return vaultHead{}, fmt.Errorf("sync deletion of retired vault: %w", err)
	}
	return head, nil
}

func (v *vaultStorage) replacementHead(name, operation string) (head vaultHead, retErr error) {
	repo, err := openVault(v.root, name)
	if err != nil {
		return head, err
	}
	defer func() { retErr = errors.Join(retErr, repo.Close()) }()
	head, err = repo.Head()
	if err != nil {
		return head, err
	}
	if head.Operation != operation {
		return vaultHead{}, errVaultStale
	}
	commit, err := repo.repo.CommitObject(plumbing.NewHash(head.Commit))
	if err != nil {
		return vaultHead{}, fmt.Errorf("read compacted head: %w", err)
	}
	if len(commit.ParentHashes) != 0 {
		return vaultHead{}, errVaultDocument
	}
	return head, nil
}
