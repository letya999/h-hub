package backend

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

const maxGitContext = 48 << 20

func BuildGitArchive(ctx context.Context, d *Docker, lock wv1.GitArchiveLock, body []byte) (string, error) {
	key, err := lock.Key()
	if err != nil || !lock.Verify(body) {
		return "", fmt.Errorf("cannot build an unverified Git archive")
	}
	tag := "hhub-package:" + key
	image, err := d.ImageID(ctx, tag)
	if !isNotFound(err) {
		return image, err
	}
	base, err := d.ActivateOCI(ctx, lock.Base)
	if err != nil {
		return "", err
	}
	build, err := gitBuildContext(base, lock, body)
	if err != nil {
		return "", err
	}
	if err := buildOffline(ctx, d, tag, build); err != nil {
		return "", err
	}
	return d.ImageID(ctx, tag)
}

func gitBuildContext(base string, lock wv1.GitArchiveLock, body []byte) (*bytes.Buffer, error) {
	dockerfile := "FROM " + base + "\nUSER 65534:65534\nCOPY --chown=65534:65534 source/ " + wv1.GitSourceDir + "/\n" +
		"WORKDIR " + wv1.GitSourceDir + "\nENV SOURCE_DATE_EPOCH=0\n"
	if len(lock.BuildArgv) > 0 {
		args, err := json.Marshal(lock.BuildArgv)
		if err != nil {
			return nil, fmt.Errorf("encode offline Git build command: %w", err)
		}
		dockerfile += "RUN " + string(args) + "\n"
	}
	stream, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("open Git archive: %w", err)
	}
	defer stream.Close() //nolint:errcheck // the reader reports content errors
	limited := &io.LimitedReader{R: stream, N: maxGitContext + 1}
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	if err := writeGitFile(w, "Dockerfile", int64(len(dockerfile)), 0o444, strings.NewReader(dockerfile)); err != nil {
		return nil, err
	}
	if err := copyGitFiles(w, tar.NewReader(limited), lock.Commit); err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, limited); err != nil || limited.N == 0 {
		return nil, fmt.Errorf("source archive exceeds its budget or has an invalid gzip envelope")
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("close offline Git context: %w", err)
	}
	return &out, nil
}

func copyGitFiles(out *tar.Writer, in *tar.Reader, commit string) error {
	prefix := ""
	seen := map[string]bool{}
	for {
		h, err := in.Next()
		if errors.Is(err, io.EOF) && len(seen) > 0 {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read Git archive member: %w", err)
		}
		if skipGitHeader(h, commit) {
			continue
		}
		root, name, _ := strings.Cut(h.Name, "/")
		if prefix == "" {
			prefix = root
		}
		if !validGitMember(h, prefix, root, name) || seen[name] {
			return fmt.Errorf("invalid or conflicting Git archive member")
		}
		seen[name] = true
		if err := writeGitFile(out, "source/"+name, h.Size, h.Mode&0o755, in); err != nil {
			return err
		}
	}
}

func skipGitHeader(h *tar.Header, commit string) bool {
	return h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeXGlobalHeader && h.PAXRecords["comment"] == commit
}

func validGitMember(h *tar.Header, prefix, root, name string) bool {
	return h.Typeflag == tar.TypeReg && prefix == root && fs.ValidPath(root) && fs.ValidPath(name) && name != "." &&
		!strings.ContainsAny(h.Name, "\\\x00") && len(name) <= 240 && h.Size >= 0 && h.Size <= maxGitContext
}

func writeGitFile(t *tar.Writer, name string, size, mode int64, r io.Reader) error {
	if err := t.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: size, Mode: mode}); err != nil {
		return fmt.Errorf("write Git context header: %w", err)
	}
	if _, err := io.CopyN(t, r, size); err != nil {
		return fmt.Errorf("write Git context member: %w", err)
	}
	return nil
}
