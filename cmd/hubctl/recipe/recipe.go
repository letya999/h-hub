// Package recipe is the thin operator client for connector recipe artifacts.
package recipe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/letya999/h-hub/cmd/hubctl/endpoints"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

// Run imports or exports a pinned recipe.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 || args[0] != "import" && args[0] != "export" {
		return fmt.Errorf("usage: hubctl recipe import <ref> | @<recipe.json>, or hubctl recipe export <ref>")
	}
	op := "RecipeImport"
	if args[0] == "export" {
		op = "RecipeExport"
	}
	client, err := recipeClient(op)
	if err != nil {
		return err
	}
	if args[0] == "export" {
		a, err := client.RecipeExport(ctx, thv1.RecipeExportReq{Ref: args[1]})
		if err != nil {
			return fmt.Errorf("export recipe: %w", err)
		}
		return writeRecipe(out, a)
	}
	req, err := readImport(args[1])
	if err != nil {
		return err
	}
	res, err := client.RecipeImport(ctx, req)
	if err != nil {
		return fmt.Errorf("import recipe: %w", err)
	}
	return writeRecipe(out, res)
}

func writeRecipe(out io.Writer, recipe any) error {
	if err := json.NewEncoder(out).Encode(recipe); err != nil {
		return fmt.Errorf("write recipe: %w", err)
	}
	return nil
}

func readImport(arg string) (thv1.RecipeImportReq, error) {
	path, file := strings.CutPrefix(arg, "@")
	if !file {
		return thv1.RecipeImportReq{Ref: arg}, nil
	}
	var req thv1.RecipeImportReq
	r, err := os.Open(path)
	if err != nil {
		return req, fmt.Errorf("open reviewed recipe: %w", err)
	}
	artifact, err := thv1.ReadRecipeArtifact(r)
	if err := errors.Join(err, r.Close()); err != nil {
		return req, fmt.Errorf("read recipe import: %w", err)
	}
	req.Artifact = &artifact
	return req, nil
}

func recipeClient(op string) (*thv1.Client, error) {
	token, tokenErr := operator.Token("", "", op, "tool-hub", "/etc/hhub/keys/operator.key")
	endpoint, endpointErr := endpoints.URL("tool-hub")
	if err := errors.Join(tokenErr, endpointErr); err != nil {
		return nil, fmt.Errorf("recipe client: %w", err)
	}
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(endpoint, token, 4*time.Minute)}}, nil
}
