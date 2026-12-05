package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"reflect"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const RecipeArtifactLimit = 1 << 16

// RecipeArtifact is the JSON form shared by hubctl and the release folder.
type RecipeArtifact struct {
	Recipe Recipe `json:"recipe"`
}

// ReadRecipeFolder reads all release artifacts before the caller applies any of them.
func ReadRecipeFolder(folder fs.FS) ([]Recipe, error) {
	entries, err := fs.ReadDir(folder, ".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read shipped recipe folder: %w", err)
	}
	var recipes []Recipe
	for _, entry := range entries {
		if entry.Name() == ".gitkeep" {
			continue
		}
		if !entry.Type().IsRegular() || path.Ext(entry.Name()) != ".json" {
			return nil, fmt.Errorf("invalid shipped recipe file %q", entry.Name())
		}
		recipe, err := readShippedRecipe(folder, entry.Name())
		if err != nil {
			return nil, err
		}
		recipes = append(recipes, recipe)
	}
	return recipes, nil
}

func readShippedRecipe(folder fs.FS, name string) (Recipe, error) {
	f, err := folder.Open(name)
	if err != nil {
		return Recipe{}, fmt.Errorf("open shipped recipe %q: %w", name, err)
	}
	a, err := ReadRecipeArtifact(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return Recipe{}, fmt.Errorf("validate shipped recipe %q: %w", name, err)
	}
	return a.Recipe, nil
}

type RecipeExportReq struct {
	Ref string `json:"ref"`
}

func (a RecipeArtifact) Validate() error {
	r := a.Recipe
	if _, err := ParseRecipeRef(r.Ref()); err != nil {
		return fmt.Errorf("artifact reference: %w", err)
	}
	if r.Digest == "" || r.Digest != r.ContentDigest() {
		return herrors.ErrStale
	}
	if !r.Compatible() || len(r.Inventory.Tools) == 0 {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return nil
}

func ReadRecipeArtifact(in io.Reader) (RecipeArtifact, error) {
	var a RecipeArtifact
	raw, err := io.ReadAll(io.LimitReader(in, RecipeArtifactLimit+1))
	if err != nil {
		return a, fmt.Errorf("read recipe artifact: %w", err)
	}
	if len(raw) > RecipeArtifactLimit {
		return a, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, fmt.Errorf("decode recipe artifact: %w", err)
	}
	// The decoder accepts earlier recipe shapes. Release files must round-trip in the current form.
	canonical, err := json.Marshal(a)
	if err != nil {
		return a, fmt.Errorf("encode recipe artifact: %w", err)
	}
	var got, want any
	gotDecoder, wantDecoder := json.NewDecoder(bytes.NewReader(raw)), json.NewDecoder(bytes.NewReader(canonical))
	gotDecoder.UseNumber()
	wantDecoder.UseNumber()
	if err := gotDecoder.Decode(&got); err != nil {
		return a, fmt.Errorf("read recipe artifact structure: %w", err)
	}
	if err := wantDecoder.Decode(&want); err != nil {
		return a, fmt.Errorf("read canonical recipe artifact: %w", err)
	}
	if !reflect.DeepEqual(got, want) {
		return a, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return a, a.Validate()
}
