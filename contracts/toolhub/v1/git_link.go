package v1

import (
	"net/url"
	"regexp"
	"strings"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

var githubSourcePath = regexp.MustCompile(`^/([A-Za-z0-9][A-Za-z0-9_-]{0,99}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99})(?:/tree/([^/]+))?/?$`)

// GitSourceLink recognizes repositories and their exact revision pages.
func GitSourceLink(raw string) (repository, revision string) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return "", ""
	}
	parts := githubSourcePath.FindStringSubmatch(u.Path)
	if parts == nil {
		return "", ""
	}
	return strings.ToLower(strings.TrimSuffix(parts[1], ".git")), parts[2]
}

// ReviewedGitRecipe resolves a repository only when the reviewed pin is unambiguous.
func ReviewedGitRecipe(installed []Recipe, repository, revision string) (Recipe, error) {
	var selected Recipe
	if revision != "" && !wv1.ValidGitCommit(revision) {
		return selected, herrors.New(herrors.CodeInvalid, "err.git-recipe-review")
	}
	prefix := "https://codeload.github.com/" + repository + "/tar.gz/"
	for _, candidate := range installed {
		commit := candidate.Packaging.Commit
		if candidate.Packaging.Kind != "git" || !wv1.ValidGitCommit(commit) ||
			!strings.EqualFold(candidate.Source, prefix+commit) || (revision != "" && revision != commit) {
			continue
		}
		if selected.Digest != "" && selected.Digest != candidate.Digest {
			return Recipe{}, herrors.New(herrors.CodeConflict, "err.git-recipe-review")
		}
		selected = candidate
	}
	if selected.Digest == "" {
		return selected, herrors.New(herrors.CodeNotFound, "err.git-recipe-review")
	}
	return selected, nil
}
