package v1

import (
	herrors "github.com/letya999/h-hub/shared/errors"
	"regexp"
	"strings"
)

type RecipeRef struct {
	Registry, Name, Version string
}

func (r RecipeRef) Bundled() bool { return r.Registry == "mcp" || r.Registry == "toolhive" }

var recipePart = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+/-]{0,180}$`)

func ParseRecipeRef(raw string) (RecipeRef, error) {
	head, version, ok := strings.Cut(raw, "@")
	registry, name, ok2 := strings.Cut(head, ":")
	if !ok || !ok2 || !recipePart.MatchString(registry) || !recipePart.MatchString(name) || !recipePart.MatchString(version) {
		return RecipeRef{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("field", "recipe") //nolint:wrapcheck // shared error form
	}
	return RecipeRef{Registry: registry, Name: name, Version: version}, nil
}

func (r Recipe) Ref() string {
	return r.Registry + ":" + r.Name + "@" + r.Version
}
