// Package recipe is the thin operator client for connector recipe import.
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

// Run imports one pinned registry record. Secret values are never accepted here.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 || args[0] != "import" {
		return fmt.Errorf("usage: hubctl recipe import <registry>:<name>@<version> | @<reviewed-json-file>")
	}
	client, err := recipeClient()
	if err != nil {
		return err
	}
	req, err := readImport(args[1])
	if err != nil {
		return err
	}
	res, err := client.RecipeImport(ctx, req)
	if err != nil {
		return fmt.Errorf("import recipe: %w", err)
	}
	if err := json.NewEncoder(out).Encode(res); err != nil {
		return fmt.Errorf("write recipe import: %w", err)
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
	defer r.Close() //nolint:errcheck // scoped recipe reader
	d := json.NewDecoder(io.LimitReader(r, 1<<16))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		return req, fmt.Errorf("decode reviewed recipe: %w", err)
	}
	return req, nil
}

func recipeClient() (*thv1.Client, error) {
	token, tokenErr := operator.Token("", "", "RecipeImport", "tool-hub", "/etc/hhub/keys/operator.key")
	endpoint, endpointErr := endpoints.URL("tool-hub")
	if err := errors.Join(tokenErr, endpointErr); err != nil {
		return nil, fmt.Errorf("recipe client: %w", err)
	}
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout(endpoint, token, 4*time.Minute)}}, nil
}
