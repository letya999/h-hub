// Package recipe is the thin operator client for connector recipe import.
package recipe

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"io"
)

// Run imports one pinned registry record. Secret values are never accepted here.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 4 || args[0] != "import" {
		return fmt.Errorf("usage: hubctl recipe import <owner> <space> <registry>:<name>@<version>")
	}
	client, err := recipeClient(ctx, args[1], args[2])
	if err != nil {
		return err
	}
	res, err := client.RecipeImport(ctx, thv1.RecipeImportReq{Ref: args[3]})
	if err != nil {
		return fmt.Errorf("import recipe: %w", err)
	}
	if err := json.NewEncoder(out).Encode(res); err != nil {
		return fmt.Errorf("write recipe import: %w", err)
	}
	return nil
}

func recipeClient(ctx context.Context, owner, space string) (*thv1.Client, error) {
	peer, err := operator.DelegatedClient(ctx, owner, space, "tool-hub")
	if err != nil {
		return nil, fmt.Errorf("recipe client: %w", err)
	}
	return &thv1.Client{T: thv1.HTTP{C: peer}}, nil
}
