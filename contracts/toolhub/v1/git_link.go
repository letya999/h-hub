package v1

import (
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func GitSourceLink(raw string) (repository, revision string) { return ev1.GitSourceLink(raw) }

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
