package registry

import (
	"fmt"
	"slices"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// DraftImport interprets a reviewed command or remote recipe import.
func DraftImport(ref thv1.RecipeRef, in thv1.RecipeImportReq) (thv1.Recipe, error) {
	var out thv1.Recipe
	if in.SSE != nil {
		return draftSSEImport(ref, in)
	}
	if ref.Registry == "command" && in.Package == nil {
		return draftCommandImport(ref, in)
	}
	return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "registry") //nolint:wrapcheck // shared error form
}

func draftSSEImport(ref thv1.RecipeRef, in thv1.RecipeImportReq) (thv1.Recipe, error) {
	if ref.Registry != "remote" || in.Package != nil || countCommandSources(in) != 0 {
		return thv1.Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	recipe, err := in.SSE.Draft(ref.Name, ref.Version)
	if err != nil {
		return recipe, fmt.Errorf("review SSE recipe: %w", err)
	}
	return recipe, nil
}

func draftCommandImport(ref thv1.RecipeRef, in thv1.RecipeImportReq) (thv1.Recipe, error) {
	if countCommandSources(in) != 1 {
		return thv1.Recipe{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	var recipe thv1.Recipe
	var err error
	switch {
	case in.File != nil:
		recipe, err = thv1.TrustedFileRecipe(ref.Name, ref.Version, *in.File)
	case in.SSH != nil:
		recipe, err = thv1.SSHRecipe(ref.Name, ref.Version, *in.SSH)
	default:
		recipe, err = in.CLI.Draft(ref.Name, ref.Version)
	}
	if err != nil {
		return recipe, fmt.Errorf("review command recipe: %w", err)
	}
	recipe.Digest = recipe.ContentDigest()
	return recipe, nil
}

func countCommandSources(in thv1.RecipeImportReq) int {
	total := 0
	if in.File != nil {
		total++
	}
	if in.SSH != nil {
		total++
	}
	if in.CLI != nil {
		total++
	}
	return total
}

// Search returns matching installed recipes without opening external sources.
func Search(installed []thv1.Recipe, query string) ([]thv1.RecipeCandidate, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	out := []thv1.RecipeCandidate{}
	for _, recipe := range installed {
		if Matches(recipe, query) {
			out = append(out, thv1.RecipeCandidate{Recipe: recipe, Imported: true, Compatible: recipe.Compatible(), Reason: recipe.CompatibilityReason()})
		}
	}
	slices.SortFunc(out, func(a, b thv1.RecipeCandidate) int { return strings.Compare(a.Recipe.Ref(), b.Recipe.Ref()) })
	return out, nil
}

func Matches(r thv1.Recipe, query string) bool {
	if _, err := thv1.ParseRecipeRef(query); err == nil {
		return strings.EqualFold(r.Ref(), query)
	}
	return strings.Contains(strings.ToLower(r.Registry+" "+r.Name+" "+r.Description), query)
}

func LaunchableRefs(recipes []thv1.Recipe) []string {
	refs := make([]string, 0, len(recipes))
	for _, recipe := range recipes {
		if recipe.Compatible() {
			refs = append(refs, recipe.Ref())
		}
	}
	slices.Sort(refs)
	return refs
}
