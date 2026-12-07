package v1

import "slices"

// ConnectorUse permits calls to explicitly selected connectors.
const ConnectorUse = "connectors.use"

// Selection is the tools passport's selection and executor policy.
type Selection struct {
	Core       []string                `json:"core" yaml:"core"`
	Extended   []string                `json:"extended" yaml:"extended"`
	Executors  map[string]ToolExecutor `json:"executors,omitempty" yaml:"executors,omitempty"`
	Connectors []string                `json:"connectors,omitempty" yaml:"connectors"`
}

// ToolExecutor names the executor and the owner's acceptance of
// delayed native revocation and the absence of per-call audit.
type ToolExecutor struct {
	Executor           string `json:"executor" yaml:"executor"`
	AcceptNativeLimits bool   `json:"accept_native_limits,omitempty" yaml:"accept_native_limits,omitempty"`
}

func (s Selection) Names() []string { return slices.Concat(s.Core, s.Extended) }

func (s Selection) SelectsConnector(target string) bool {
	return slices.Contains(s.Connectors, target)
}

func (s Selection) Executor(name string) string {
	if executor, exists := s.Executors[name]; exists {
		return executor.Executor
	}
	return "toolhub"
}
