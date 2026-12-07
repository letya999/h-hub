package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadOptionalBoundedFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if data, err := ReadOptionalBoundedFile(filepath.Join(dir, "absent"), "access.yaml", 8); data != nil || err != nil {
		t.Fatalf("missing installation directory: %q, %v", data, err)
	}
	if data, err := ReadOptionalBoundedFile(dir, "access.yaml", 8); data != nil || err != nil {
		t.Fatalf("missing optional file: %q, %v", data, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "access.yaml"), []byte("reviewed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadOptionalBoundedFile(dir, "access.yaml", 8); string(data) != "reviewed" || err != nil {
		t.Fatalf("read installed declarations: %q, %v", data, err)
	}
	if _, err := ReadOptionalBoundedFile(dir, "access.yaml", 1); !errors.Is(err, ErrFileSize) {
		t.Fatalf("expected file size refusal: %v", err)
	}
	if err := os.Symlink("access.yaml", filepath.Join(dir, "alias.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOptionalBoundedFile(dir, "alias.yaml", 8); err == nil {
		t.Fatal("accepted a link instead of the installed declaration")
	}
}
