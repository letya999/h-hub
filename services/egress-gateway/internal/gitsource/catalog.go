package gitsource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const gitPythonBase = "docker.io/library/python@sha256:9ef1a599f863231c3d91e941389bfdc4a2d6070557243d54df1a4e57015b960e"

func Read(ctx context.Context, repository, revision string,
	fetch func(context.Context, string) ([]byte, error)) (ev1.CatalogRecord, error) {
	var out ev1.CatalogRecord
	commit, err := resolveGitCommit(ctx, repository, revision, fetch)
	if err != nil {
		return out, err
	}
	source := "https://codeload.github.com/" + repository + "/tar.gz/" + commit
	raw, err := fetchReviewedGit(ctx, source, fetch)
	if err != nil {
		return out, err
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(raw))
	argv, err := gitLaunch(raw, nil, commit)
	if err != nil {
		return out, err
	}
	out = ev1.CatalogRecord{Source: "git", Name: repository, Version: commit, Provenance: source,
		LaunchArgs: argv, Git: &wv1.PackageLock{URL: source, SHA256: pin, Base: gitPythonBase, Git: &wv1.GitBuildInput{Commit: commit}}}
	return out, nil
}

func fetchReviewedGit(ctx context.Context, source string, fetch func(context.Context, string) ([]byte, error)) ([]byte, error) {
	raw, err := fetch(ctx, source)
	if err == nil {
		return raw, nil
	}
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return nil, herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "repository") //nolint:wrapcheck // shared error form
	}
	return nil, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
}

func resolveGitCommit(ctx context.Context, repository, revision string,
	fetch func(context.Context, string) ([]byte, error)) (string, error) {
	if wv1.ValidGitCommit(revision) {
		return revision, nil
	}
	if revision != "" {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "revision") //nolint:wrapcheck // shared error form
	}
	raw, err := fetchReviewedGit(ctx, "https://api.github.com/repos/"+repository+"/commits/HEAD", fetch)
	if err != nil {
		return "", err
	}
	var commit struct{ SHA string }
	if json.Unmarshal(raw, &commit) != nil || !wv1.ValidGitCommit(commit.SHA) {
		return "", herrors.New(herrors.CodeUnavailable, "err.unavailable").With("cause", "unsupported repository layout") //nolint:wrapcheck // shared error form
	}
	return commit.SHA, nil
}

func gitLaunch(raw []byte, declared []string, revision string) ([]string, error) {
	if wv1.ValidGitProgram(declared) {
		return declared, nil
	}
	f, err := rootGitEntrypoint(raw)
	if err != nil {
		gap := herrors.Wrap(herrors.CodeInvalid, "err.connector-needs-review", err)
		gap.Args = map[string]any{"part": "launch", "revision": revision}
		return nil, gap
	}
	return []string{"/usr/local/bin/python3", "-I", wv1.GitSourceDir + "/" + f}, nil
}

func rootGitEntrypoint(raw []byte) (file string, resultErr error) {
	reader, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("open Git source archive: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	const budget = 16 << 20
	stream := &io.LimitedReader{R: reader, N: budget}
	return scanGitRoot(stream)
}

func scanGitRoot(stream *io.LimitedReader) (string, error) {
	archive := tar.NewReader(stream)
	found := ""
	for {
		member, err := archive.Next()
		if err != nil {
			return finishedGitRoot(found, stream.N, err)
		}
		file := pythonEntrypoint(member)
		if file == "" {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("multiple root Python entries")
		}
		found = file
	}
}

// finishedGitRoot answers a scan that ran out of archive: exactly one root
// entry inside the byte budget succeeds, and every other ending is a refusal.
func finishedGitRoot(found string, remaining int64, err error) (string, error) {
	if errors.Is(err, io.EOF) && remaining > 0 && found != "" {
		return found, nil
	}
	return "", fmt.Errorf("no unique root Python entry in bounded archive: %w", err)
}

func pythonEntrypoint(member *tar.Header) string {
	_, file, _ := strings.Cut(member.Name, "/")
	if member.Typeflag == tar.TypeReg && path.Dir(file) == "." && slices.Contains([]string{"server.py", "mcp_server.py"}, file) {
		return file
	}
	return ""
}
