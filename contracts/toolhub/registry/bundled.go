package registry

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

func ReadBundled(bundle fs.FS, source string) ([]Server, error) {
	data, err := fs.ReadFile(bundle, "platform/registries/"+source+".registry")
	if err != nil {
		return nil, fmt.Errorf("registry fixture %s: %w", source, err)
	}
	return Decode(data)
}

func DraftBundled(bundle fs.FS, source string, server Server) (thv1.Recipe, error) {
	tools, err := reviewedRecipeTools(bundle, thv1.RecipeRef{Registry: source, Name: server.Name, Version: server.Version})
	if err != nil {
		return thv1.Recipe{}, err
	}
	return Draft(source, server, tools)
}

func FindBundled(bundle fs.FS, source, name, version string) (Server, error) {
	servers, err := ReadBundled(bundle, source)
	if err != nil {
		return Server{}, err
	}
	for _, server := range servers {
		if server.Name == name && server.Version == version {
			return server, nil
		}
	}
	return Server{}, herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "recipe") //nolint:wrapcheck // shared error form
}

// DraftImport interprets a reviewed command or a bundled catalog entry.
func DraftImport(bundle fs.FS, ref thv1.RecipeRef, in thv1.RecipeImportReq) (thv1.Recipe, error) {
	var out thv1.Recipe
	if in.SSE != nil {
		return draftSSEImport(ref, in)
	}
	if ref.Registry == "command" && in.Package == nil {
		return draftCommandImport(ref, in)
	}
	if in.Package != nil || in.CLI != nil || in.SSH != nil || in.File != nil || !ref.Bundled() {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "registry") //nolint:wrapcheck // shared error form
	}
	record, err := FindBundled(bundle, ref.Registry, ref.Name, ref.Version)
	if err != nil {
		return out, fmt.Errorf("find bundled recipe: %w", err)
	}
	return DraftBundled(bundle, ref.Registry, record)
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

// Search returns matching installed and bundled recipes without opening external sources.
func Search(bundle fs.FS, installed []thv1.Recipe, query string) ([]thv1.RecipeCandidate, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	out := []thv1.RecipeCandidate{}
	seen := map[string]bool{}
	for _, recipe := range installed {
		seen[recipe.Ref()] = true
		if Matches(recipe, query) {
			out = append(out, thv1.RecipeCandidate{Recipe: recipe, Imported: true, Compatible: recipe.Compatible(), Reason: recipe.CompatibilityReason()})
		}
	}
	for _, source := range []string{"mcp", "toolhive"} {
		servers, err := ReadBundled(bundle, source)
		if err != nil {
			return nil, fmt.Errorf("read bundled registry: %w", err)
		}
		for _, server := range servers {
			draft, err := DraftBundled(bundle, source, server)
			if err != nil || seen[draft.Ref()] || !Matches(draft, query) {
				continue
			}
			out = append(out, thv1.RecipeCandidate{Recipe: draft, Compatible: draft.Compatible(), Reason: draft.CompatibilityReason()})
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

func reviewedRecipeTools(bundle fs.FS, ref thv1.RecipeRef) (map[string]string, error) {
	data, err := fs.ReadFile(bundle, "platform/registry-tools.yaml")
	if err != nil {
		return nil, fmt.Errorf("read tool grants: %w", err)
	}
	var reviews map[string]map[string]string
	if err := yaml.Unmarshal(data, &reviews); err != nil {
		return nil, fmt.Errorf("parse tool grants: %w", err)
	}
	out := reviews[ref.Registry+":"+ref.Name+"@"+ref.Version]
	if len(out) == 0 {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return out, nil
}

type operatorRecipeFile struct {
	Recipes []thv1.Recipe `yaml:"recipes"`
}

func ReadOperatorCatalog(bundle fs.FS) ([]thv1.Recipe, error) {
	data, err := fs.ReadFile(bundle, "platform/operator-recipes.yaml")
	if err != nil {
		return nil, fmt.Errorf("operator recipe catalog: %w", err)
	}
	var doc operatorRecipeFile
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("operator recipe catalog parse: %w", err)
	}
	for i := range doc.Recipes {
		doc.Recipes[i].Digest = doc.Recipes[i].ContentDigest()
	}
	return doc.Recipes, nil
}
