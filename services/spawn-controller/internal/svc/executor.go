package svc

import (
	"maps"
	"slices"

	herrors "github.com/letya999/h-hub/shared/errors"
)

func validateExecutors(tools ToolsPassport) error {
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
