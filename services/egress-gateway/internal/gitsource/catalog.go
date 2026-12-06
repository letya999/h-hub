package gitsource

import (
	"archive/tar"
	"bytes"
	"cmp"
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
	canonical, commit, err := resolveGitCommit(ctx, repository, revision, fetch)
	if err != nil {
		return out, err
	}
	source := "https://codeload.github.com/" + canonical + "/tar.gz/" + commit
	raw, err := fetchReviewedGit(ctx, source, fetch)
	if err != nil {
		return out, err
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(raw))
	argv, err := gitLaunch(raw, commit)
	if err != nil {
		return out, err
	}
	publisher, _, _ := strings.Cut(canonical, "/")
	out = ev1.CatalogRecord{Source: "git", Name: canonical, Version: commit, Provenance: source, SourceRenamed: repository != canonical, Publisher: publisher,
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
	fetch func(context.Context, string) ([]byte, error)) (string, string, error) {
	if revision != "" && !wv1.ValidGitCommit(revision) {
		return "", "", herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "revision") //nolint:wrapcheck // shared error form
	}
	const api = "https://api.github.com/repos/"
	raw, err := fetchReviewedGit(ctx, api+repository+"/commits/"+cmp.Or(revision, "HEAD"), fetch)
	if err != nil {
		return "", "", err
	}
	var commit struct{ SHA, URL string }
	if json.Unmarshal(raw, &commit) != nil || !wv1.ValidGitCommit(commit.SHA) || revision != "" && revision != commit.SHA {
		return "", "", herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	canonical := gitCommitRepository(commit.URL, commit.SHA)
	if canonical == "" {
		return "", "", herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return canonical, commit.SHA, nil
}

func gitCommitRepository(endpoint, commit string) string {
	rest, prefix := strings.CutPrefix(endpoint, "https://api.github.com/repos/")
	name, suffix := strings.CutSuffix(rest, "/commits/"+commit)
	canonical, rev := ev1.GitSourceLink("https://github.com/" + name)
	if !prefix || !suffix || rev != "" {
		return ""
	}
	return canonical
}

func gitLaunch(raw []byte, revision string) ([]string, error) {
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
