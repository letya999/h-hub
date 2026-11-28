package svc

import (
	"errors"
	"io"
	"io/fs"
	"os"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const maxWorkspaceEntries = 256

func boundedDirectory(root *os.Root, rel string) ([]os.DirEntry, error) {
	dir, err := root.Open(rel)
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

func workspaceIO(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return herrors.Wrap(herrors.CodeNotFound, "err.workspace-missing", err)
	}
	return herrors.Wrap(herrors.CodeInvalid, "err.workspace-file", err)
}
