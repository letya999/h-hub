package v1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	mcpv1 "github.com/letya999/h-hub/contracts/worker/mcp"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WorkerProbe is the reviewed inventory a freshly launched connector worker reports.
type WorkerProbe struct {
	Digest       string
	Schemas      map[string]json.RawMessage
	Descriptions map[string]string
	ReadOnly     []string
}

func ProbeWorkerRecipe(ctx context.Context, recipe Recipe, worker mcpv1.Worker) (WorkerProbe, error) {
	if recipe.Executor() == "cli" {
		sum := sha256.Sum256([]byte("cli\x00" + recipe.Digest))
		inventory := hex.EncodeToString(sum[:])
		if recipe.Launch.CLI != nil {
			return WorkerProbe{Digest: inventory, Schemas: CommandSchemas(recipe)}, nil
		}
		probe := WorkerProbe{Digest: inventory}
		return probe, herrors.Context("probe worker recipe", wv1.ProbeCLI(ctx, worker.Slot, worker.Token, worker.Key))
	}
	found, err := mcpv1.Probe(ctx, worker)
	if err != nil {
		return WorkerProbe{}, fmt.Errorf("probe connector worker: %w", err)
	}
	if recipe.Inventory.Digest != "" && found.Digest != recipe.Inventory.Digest {
		return WorkerProbe{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	schemas, err := found.SchemasFor(recipe.Inventory.Tools)
	if err != nil {
		return WorkerProbe{}, fmt.Errorf("validate discovered tools: %w", err)
	}
	readonly := found.ReadOnlyFor(schemas)
	if !reviewedReads(recipe.Inventory, readonly) {
		return WorkerProbe{}, herrors.ErrStale
	}
	return WorkerProbe{Digest: found.Digest, Schemas: schemas, Descriptions: found.DescriptionsFor(schemas), ReadOnly: readonly}, nil
}

func reviewedReads(expected RecipeInventory, observed []string) bool {
	for _, name := range expected.ReadOnly {
		if !slices.Contains(observed, name) {
			return false
		}
	}
	return true
}

type WorkerToolCall struct {
	Recipe            Recipe
	Actual, Inventory string
	Arguments         json.RawMessage
}

func CallWorkerRecipe(ctx context.Context, worker mcpv1.Worker, c WorkerToolCall) (json.RawMessage, error) {
	if c.Recipe.Executor() == "cli" {
		wrappedValue, operationErr := wv1.CallCLI(ctx, worker.Slot, worker.Token, worker.Key, wv1.CLIInput{Args: c.Arguments, Envelope: worker.Envelope})
		return wrappedValue, herrors.Context("call worker recipe", operationErr)
	}
	result, err := mcpv1.Call(ctx, worker, c.Inventory, &mcp.CallToolParams{Name: c.Actual, Arguments: c.Arguments})
	if err != nil {
		return nil, fmt.Errorf("invoke connector worker: %w", err)
	}
	wrappedValue, operationErr := json.Marshal(result)
	return wrappedValue, herrors.Context("call worker recipe", operationErr)
}

func GrantedOCIWorkerTools(recipe *wv1.OCI, grants []string) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(recipe.Tools)), func(name string) bool {
		return !slices.Contains(grants, recipe.Tools[name])
	})
}

func ProjectOCIWorkerTools(recipe *wv1.OCI, names []string, found mcpv1.Inventory) ([]ConnectorProjection, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if recipe.Executor == "cli" {
		return []ConnectorProjection{{Name: names[0], Capability: recipe.Tools[names[0]], Description: names[0],
			Schema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}}, nil
	}
	if found.Digest != recipe.Inventory {
		return nil, nil
	}
	out := make([]ConnectorProjection, 0, len(names))
	for _, name := range names {
		tool := found.Tools[name]
		if tool == nil {
			return nil, errors.New("approved MCP tool missing from inventory")
		}
		params, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("encode projected MCP schema: %w", err)
		}
		out = append(out, ConnectorProjection{Name: name, Description: tool.Description, Schema: params, Capability: recipe.Tools[name]})
	}
	return out, nil
}
