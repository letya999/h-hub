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
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/httpapi"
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
	token, tokenErr := operator.Token(owner, space, "tool-hub", "identity-hub", "/etc/hhub/keys/operator.key")
	identityEndpoint, identityErr := endpoints.URL("identity-hub")
	if err := errors.Join(tokenErr, identityErr); err != nil {
		return nil, fmt.Errorf("recipe identity client: %w", err)
	}
	id := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(identityEndpoint, token)}}
	delegated, actErr := id.ActAs(ctx, idv1.ActAsReq{Owner: owner, Space: space, Aud: "tool-hub"})
	toolEndpoint, toolErr := endpoints.URL("tool-hub")
	if err := errors.Join(actErr, toolErr); err != nil {
		return nil, fmt.Errorf("recipe tool client: %w", err)
	}
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClient(toolEndpoint, delegated.Token)}}, nil
}
