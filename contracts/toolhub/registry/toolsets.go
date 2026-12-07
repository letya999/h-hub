package registry

import (
	"encoding/json"
	"fmt"
	"io/fs"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"gopkg.in/yaml.v3"
)

// toolsetFile is the embedded platform/toolsets.yaml: the registry
// of what tools exist, grouped by the toolset a model can see.
type toolsetFile struct {
	Toolsets []Toolset `yaml:"toolsets"`
}

// toolset defines the model surface and the implementation available
// when the tools passport selects the tool-hub executor.
type Toolset struct {
	Executor string           `yaml:"-"`
	Name     string           `yaml:"name"`
	Provider string           `yaml:"provider"`
	Tools    []ToolDefinition `yaml:"tools"`
}

// ToolDefinition is one tool: its model-facing text and the single
// capability from the catalog it requires. Params carries the yaml
// argument schema; Parameters is its JSON form for the contract.
type ToolDefinition struct {
	Name        string          `yaml:"name"`
	Description string          `yaml:"description"`
	Capability  string          `yaml:"capability"`
	Params      map[string]any  `yaml:"parameters"`
	Parameters  json.RawMessage `yaml:"-"`
	Target      string          `yaml:"-"`
	ConnectorID string          `yaml:"-"`
	Actual      string          `yaml:"-"`
	ReadOnly    bool            `yaml:"-"`
}

type ToolCatalog map[string]Toolset

// MustLoadToolCatalog loads and validates the embedded platform definitions.
func MustLoadToolCatalog(assets fs.FS) ToolCatalog {
	data, err := fs.ReadFile(assets, "platform/toolsets.yaml")
	if err != nil {
		panic(fmt.Sprintf("toolsets: %v", err))
	}
	var f toolsetFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		panic(fmt.Sprintf("toolsets parse: %v", err))
	}
	out := map[string]Toolset{}
	toolNames := map[string]bool{}
	for _, ts := range f.Toolsets {
		if ts.Name == "" || out[ts.Name].Name != "" {
			panic(fmt.Sprintf("toolsets: bad or duplicate %q", ts.Name))
		}
		for i := range ts.Tools {
			checkTool(&ts.Tools[i], toolNames)
		}
		out[ts.Name] = ts
	}
	return out
}

// checkTool validates one registry tool and bakes its schema.
func checkTool(t *ToolDefinition, names map[string]bool) {
	if t.Name == "" || names[t.Name] {
		panic(fmt.Sprintf("toolsets: bad or duplicate tool %q", t.Name))
	}
	names[t.Name] = true
	raw, err := json.Marshal(t.Params)
	if err != nil {
		panic(fmt.Sprintf("toolsets: %s params: %v", t.Name, err))
	}
	t.Parameters = raw
}

func (c ToolCatalog) Project(tools thv1.Selection, grants map[string]bool) (thv1.ProjectionResp, error) {
	selected, err := c.SelectedToolsets(tools)
	if err != nil {
		return thv1.ProjectionResp{}, err
	}
	out := thv1.ProjectionResp{
		Core:     c.projectSection(tools.Core, selected, grants),
		Extended: c.projectSection(tools.Extended, selected, grants),
	}
	if grants["tools.use"] {
		out.NativeAccept = map[string]bool{}
		for _, name := range tools.Names() {
			if tools.Executor(name) == "harness" {
				out.Native = append(out.Native, name)
				out.NativeAccept[name] = tools.Executors[name].AcceptNativeLimits
			}
		}
	}
	return out, nil
}

func (c ToolCatalog) projectSection(names []string, selected, grants map[string]bool) []thv1.ToolInfo {
	var out []thv1.ToolInfo
	for _, tsName := range names {
		if !selected[tsName] {
			continue
		}
		for _, t := range c[tsName].Tools {
			if t.permitted(grants) {
				out = append(out, t.Info(tsName))
			}
		}
	}
	return out
}

func (t ToolDefinition) Info(tsName string) thv1.ToolInfo {
	return thv1.ToolInfo{Toolset: tsName, Name: t.Name,
		Description: t.Description, Parameters: t.Parameters}
}

// tool looks up one tool by toolset and name.
func (c ToolCatalog) Lookup(tsName, name string) (ToolDefinition, bool) {
	ts, ok := c[tsName]
	if !ok {
		return ToolDefinition{}, false
	}
	for _, t := range ts.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return ToolDefinition{}, false
}

// decide is the admission decision core: the tool must exist in the
// registry, its toolset must be selected by the spec, and the tool's
// capability must be granted. The caller reads the spec first and
// decides after — never under a lock (step-4 rule).
func (c ToolCatalog) DecideToolRights(selected map[string]bool, grants map[string]bool,
	tsName, name string) (allowed bool, caps []string, reason string) {
	t, ok := c.Lookup(tsName, name)
	if !ok {
		return false, nil, "err.tool-denied"
	}
	caps = []string{t.Capability}
	if t.ConnectorID != "" && t.Capability != thv1.ConnectorUse {
		caps = append(caps, thv1.ConnectorUse)
	}
	if !selected[tsName] || !t.permitted(grants) {
		return false, caps, "err.tool-denied"
	}
	return true, caps, ""
}

func (t ToolDefinition) permitted(grants map[string]bool) bool {
	return grants[t.Capability] && (t.ConnectorID == "" || grants[thv1.ConnectorUse])
}

func (t Toolset) matchesExecutor(executor string) bool {
	if t.Executor == "" {
		return executor == "toolhub"
	}
	return t.Executor == executor
}

// SelectedToolsets returns the selection executed by this service.
func (c ToolCatalog) SelectedToolsets(tools thv1.Selection) (map[string]bool, error) {
	out := map[string]bool{}
	for _, name := range tools.Names() {
		executor := tools.Executor(name)
		if executor == "harness" {
			continue
		}
		ts, ok := c[name]
		if !ok || !ts.matchesExecutor(executor) {
			return nil, herrors.New(herrors.CodeInvalid,
				"err.invalid-arg").With("toolset", name)
		}
		out[name] = true
	}
	return out, nil
}
