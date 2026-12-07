package hermes

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"gopkg.in/yaml.v3"
)

// WriteConfig translates the neutral launch projection into the pinned
// Hermes schema. harness-runtime is the only owner of that schema, the
// native inventory, masks, context parameters and loopback addresses.
func WriteConfig(dir string, projection thv1.ProjectionResp) error {
	sets := []string{}
	if len(projection.Native) > 0 {
		sets = append(sets, "hhub_native")
	}
	sets = append(sets, "hhub")
	rules, err := nativeRules(projection)
	if err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "tools.json"), rules); err != nil {
		return err
	}
	return writeJSONFile(filepath.Join(dir, "config.yaml"), map[string]any{
		"model": map[string]any{"provider": "custom", "default": "hhub", "base_url": "http://127.0.0.1:8643/v1",
			"api_key": "local-adapter", "context_length": 262144},
		"gateway":           map[string]bool{"multiplex_profiles": true},
		"agent":             map[string]any{"disabled_toolsets": []string{"hhub_disabled", "memory"}},
		"memory":            map[string]any{"memory_enabled": false, "user_profile_enabled": false, "provider": ""},
		"auxiliary":         map[string]any{"title_generation": map[string]bool{"enabled": false}},
		"platform_toolsets": map[string][]string{"api_server": sets},
		"skills":            map[string]any{"project_discovery": false, "external_dirs": []string{}},
		"tools":             map[string]any{"tool_search": map[string]string{"enabled": "off"}},
		"plugins":           map[string][]string{"enabled": {"hhub"}},
	})
}

//go:embed hermes-inventory.yaml
var pinnedInventory []byte

type hermesTool struct {
	Name   string
	Effect string
}

var hermesTools = mustHermesTools()

func mustHermesTools() []hermesTool {
	var inventory struct{ Tools []hermesTool }
	if err := yaml.Unmarshal(pinnedInventory, &inventory); err != nil {
		panic(fmt.Sprintf("decode pinned Hermes inventory: %v", err))
	}
	return inventory.Tools
}

type renderedTools struct {
	thv1.ProjectionResp
	Denied []string `json:"denied_native"`
}

func nativeRules(p thv1.ProjectionResp) (renderedTools, error) {
	out := renderedTools{ProjectionResp: p}
	for _, name := range p.Native {
		if name == "memory" {
			return renderedTools{}, fmt.Errorf("native Hermes memory is disabled")
		}
		i := slices.IndexFunc(hermesTools, func(t hermesTool) bool { return t.Name == name })
		if i < 0 {
			return renderedTools{}, fmt.Errorf("unknown native Hermes tool %q", name)
		}
		effect := hermesTools[i].Effect
		if effect != "nothing" && effect != "workspace" && !p.NativeAccept[name] {
			return renderedTools{}, fmt.Errorf("native Hermes tool %q requires accepted %s limits", name, effect)
		}
	}
	for _, tool := range hermesTools {
		if !slices.Contains(p.Native, tool.Name) {
			out.Denied = append(out.Denied, tool.Name)
		}
	}
	return out, nil
}

func writeJSONFile(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("replace %s: %w", filepath.Base(path), err)
	}
	if err := os.WriteFile(path, data, 0o444); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		return fmt.Errorf("seal %s: %w", filepath.Base(path), err)
	}
	return nil
}
