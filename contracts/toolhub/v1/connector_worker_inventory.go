package v1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	mcpv1 "github.com/letya999/h-hub/contracts/worker/mcp"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func ProbeWorkerRecipe(ctx context.Context, recipe Recipe, worker mcpv1.Worker) (string, map[string]json.RawMessage, error) {
	if recipe.Executor() == "cli" {
		sum := sha256.Sum256([]byte("cli\x00" + recipe.Digest))
		inventory := hex.EncodeToString(sum[:])
		if recipe.Launch.CLI != nil {
			return inventory, CommandSchemas(recipe), nil
		}
		return inventory, nil, wv1.ProbeCLI(ctx, worker.Slot, worker.Token, worker.Key) //nolint:wrapcheck // assigned worker labels failure
	}
	found, err := mcpv1.Probe(ctx, worker)
	if err != nil {
		return "", nil, fmt.Errorf("probe connector worker: %w", err)
	}
	if recipe.Inventory.Digest != "" && found.Digest != recipe.Inventory.Digest {
		return "", nil, herrors.New(herrors.CodeConflict, "err.stale")
	}
	schemas, err := found.SchemasFor(recipe.Inventory.Tools)
	if err != nil {
		return "", nil, fmt.Errorf("validate discovered tools: %w", err)
	}
	return found.Digest, schemas, nil
}

type WorkerToolCall struct {
	Recipe            Recipe
	Actual, Inventory string
	Arguments         json.RawMessage
}

func CallWorkerRecipe(ctx context.Context, worker mcpv1.Worker, c WorkerToolCall) (json.RawMessage, error) {
	if c.Recipe.Executor() == "cli" {
		return wv1.CallCLI(ctx, worker.Slot, worker.Token, worker.Key, c.Arguments) //nolint:wrapcheck // the CLI transport labels failures
	}
	result, err := mcpv1.Call(ctx, worker, c.Inventory, &mcp.CallToolParams{Name: c.Actual, Arguments: c.Arguments})
	if err != nil {
		return nil, fmt.Errorf("invoke connector worker: %w", err)
	}
	return json.Marshal(result) //nolint:wrapcheck // serializes the MCP SDK result
}
