// Package recipe is the thin operator client for connector recipe import.
package recipe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/letya999/h-hub/cmd/hubctl/endpoints"
	"github.com/letya999/h-hub/cmd/hubctl/operator"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

// Run imports one pinned registry record. Secret values are never accepted here.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 || args[0] != "import" {
		return fmt.Errorf("usage: hubctl recipe import <registry>:<name>@<version>")
	}
	client, err := recipeClient()
	if err != nil {
		return err
	}
	res, err := client.RecipeImport(ctx, thv1.RecipeImportReq{Ref: args[1]})
	if err != nil {
		return fmt.Errorf("import recipe: %w", err)
	}
	if err := json.NewEncoder(out).Encode(res); err != nil {
		return fmt.Errorf("write recipe import: %w", err)
	}
	return nil
}

func recipeClient() (*thv1.Client, error) {
	token, tokenErr := operator.Token("", "", "RecipeImport", "tool-hub", "/etc/hhub/keys/operator.key")
	endpoint, endpointErr := endpoints.URL("tool-hub")
	if err := errors.Join(tokenErr, endpointErr); err != nil {
		return nil, fmt.Errorf("recipe client: %w", err)
	}
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(endpoint, token)}}, nil
}
