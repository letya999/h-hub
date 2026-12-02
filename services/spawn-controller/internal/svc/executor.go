package svc

import (
	"maps"
	"slices"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func validateExecutors(tools ToolsPassport) error {
	if tools.Connectors != nil {
		seen := make(map[string]bool, len(*tools.Connectors))
		for _, name := range *tools.Connectors {
			if name == "" || name != thv1.ConnectorTarget(name) || seen[name] {
				return herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("leaf", "tools.connectors") //nolint:wrapcheck // shared error form
			}
			seen[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tools.Executors)) {
		choice := tools.Executors[name]
		switch choice.Executor {
		case "toolhub", "mcp", "cli":
			if !choice.AcceptNativeLimits {
				continue
			}
		case "harness":
			continue
		}
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg"). //nolint:wrapcheck // shared error form
										With("tool", name).With("executor", choice.Executor)
	}
	return nil
}
