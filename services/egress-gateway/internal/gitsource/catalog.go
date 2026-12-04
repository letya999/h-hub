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
	"reflect"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const gitPythonBase = "docker.io/library/python@sha256:9ef1a599f863231c3d91e941389bfdc4a2d6070557243d54df1a4e57015b960e"

func Read(ctx context.Context, repository, revision string, declarations []ev1.DeclaredAccess,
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
	declaration, err := gitDeclaration(declarations, source, pin, commit)
	if err != nil {
		return out, err
	}
	argv, err := gitLaunch(raw, declaration.Args, commit)
	if err != nil {
		return out, err
	}
	out = ev1.CatalogRecord{Source: "git", Name: repository, Version: commit, Provenance: source,
		Tools: declaration.Tools, LaunchArgs: argv, LaunchEnv: declaration.Environment, PeerEnv: declaration.PeerEnv,
		Git: reviewedBuild(declaration, commit), Access: declaredAccess(declaration)}
	return out, nil
}

func declaredAccess(d ev1.DeclaredAccess) *ev1.ConnectorAccess {
	if d.Access.Origin == "" {
		return nil
	}
	return &d.Access
}

func reviewedBuild(d ev1.DeclaredAccess, commit string) *wv1.PackageLock {
	if d.GitBuild != nil {
		return d.GitBuild
	}
	return &wv1.PackageLock{URL: d.Source, SHA256: d.Pin, Base: gitPythonBase, Git: &wv1.GitBuildInput{Commit: commit}}
}

func fetchReviewedGit(ctx context.Context, source string, fetch func(context.Context, string) ([]byte, error)) ([]byte, error) {
	raw, err := fetch(ctx, source)
	if err == nil {
		return raw, nil
	}
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return nil, herrors.New(herrors.CodeNotFound, "err.git-recipe-review")
	}
	return nil, herrors.Wrap(herrors.CodeUnavailable, "err.unavailable", err)
}

func resolveGitCommit(ctx context.Context, repository, revision string,
	fetch func(context.Context, string) ([]byte, error)) (string, error) {
	if wv1.ValidGitCommit(revision) {
		return revision, nil
	}
	if revision != "" {
		return "", herrors.New(herrors.CodeInvalid, "err.git-recipe-review")
	}
	raw, err := fetchReviewedGit(ctx, "https://api.github.com/repos/"+repository+"/commits/HEAD", fetch)
	if err != nil {
		return "", err
	}
	var commit struct{ SHA string }
	if json.Unmarshal(raw, &commit) != nil || !wv1.ValidGitCommit(commit.SHA) {
		return "", herrors.New(herrors.CodeInvalid, "err.git-recipe-review")
	}
	return commit.SHA, nil
}

func gitDeclaration(rows []ev1.DeclaredAccess, source, pin, revision string) (ev1.DeclaredAccess, error) {
	var empty ev1.DeclaredAccess
	matches := slices.DeleteFunc(slices.Clone(rows), func(d ev1.DeclaredAccess) bool { return d.Source != source })
	if len(matches) == 0 {
		return empty, gitReviewGap(herrors.CodeNotFound, revision, pin)
	}
	if len(matches) != 1 || !validGitDeclaration(matches[0], pin) {
		return empty, gitReviewGap(herrors.CodeConflict, revision, pin)
	}
	return matches[0], nil
}

func gitReviewGap(code herrors.Code, revision, pin string) *herrors.Error {
	err := herrors.New(code, "err.git-access-review")
	err.Args = map[string]any{"revision": revision, "pin": pin}
	return err
}

func validGitDeclaration(d ev1.DeclaredAccess, pin string) bool {
	if d.Pin != pin || d.Image != "" || d.OAuth != nil || len(d.Aliases) != 0 || d.Revision != 0 ||
		len(d.Args) > 0 && !wv1.ValidGitProgram(d.Args) {
		return false
	}
	if !reviewedGitBuild(d) {
		return false
	}
	peer := wv1.PeerBinding{Credential: d.PeerEnv, URL: d.Access.PeerURLEnv, FileEnv: d.Access.PeerFileEnv}
	return reviewedGitAccess(d) && wv1.ValidMCPEnvironment(d.Environment, peer)
}

func reviewedGitBuild(d ev1.DeclaredAccess) bool {
	lock := d.GitBuild
	return lock == nil || lock.Git != nil && lock.URL == d.Source && lock.SHA256 == d.Pin && lock.Validate() == nil
}

func reviewedGitAccess(d ev1.DeclaredAccess) bool {
	if d.Access.Origin == "" {
		return d.PeerEnv == "" && reflect.DeepEqual(d.Access, ev1.ConnectorAccess{})
	}
	return d.PeerEnv != "" && d.Access.RemoteEndpoint == "" && d.Access.Verification != nil && d.Access.Valid()
}

func gitLaunch(raw []byte, declared []string, revision string) ([]string, error) {
	if wv1.ValidGitProgram(declared) {
		return declared, nil
	}
	f, err := rootGitEntrypoint(raw)
	if err != nil {
		gap := herrors.Wrap(herrors.CodeInvalid, "err.git-launch-review", err)
		gap.Args = map[string]any{"revision": revision}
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
		if errors.Is(err, io.EOF) && stream.N > 0 && found != "" {
			return found, nil
		}
		if err != nil {
			return "", fmt.Errorf("no unique root Python entry in bounded archive: %w", err)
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

func pythonEntrypoint(member *tar.Header) string {
	_, file, _ := strings.Cut(member.Name, "/")
	if member.Typeflag == tar.TypeReg && path.Dir(file) == "." && slices.Contains([]string{"server.py", "mcp_server.py"}, file) {
		return file
	}
	return ""
}
