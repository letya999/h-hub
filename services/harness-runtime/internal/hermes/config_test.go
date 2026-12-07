package hermes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func TestWriteConfigTranslatesNeutralProjection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	projection := thv1.ProjectionResp{Digest: "sha256:abc", Native: []string{"web_search"},
		NativeAccept: map[string]bool{"web_search": true},
		Catalog:      []thv1.ToolInfo{{Toolset: "probe", Name: "probe_echo"}}}
	if err := WriteConfig(dir, projection); err != nil {
		t.Fatal(err)
	}
	assertNativeMask(t, readJSONFile(t, filepath.Join(dir, "tools.json")))
	assertHermesConfig(t, readConfigFile(t, filepath.Join(dir, "config.yaml")))
	assertConfigReadOnly(t, dir)
}

func assertNativeMask(t *testing.T, tools renderedTools) {
	t.Helper()
	if slices.Contains(tools.Denied, "web_search") || !slices.Contains(tools.Denied, "terminal") {
		t.Fatalf("native mask does not match the projection: %+v", tools.Denied)
	}
}

func assertHermesConfig(t *testing.T, config map[string]any) {
	t.Helper()
	platforms := configObject(t, config, "platform_toolsets")
	setsValue, ok := platforms["api_server"].([]any)
	if !ok || len(setsValue) != 2 || setsValue[0] != "hhub_native" || setsValue[1] != "hhub" {
		t.Fatalf("upstream toolsets do not match the projection: %v", platforms["api_server"])
	}
	model := configObject(t, config, "model")
	contextLength, numeric := model["context_length"].(float64)
	if !numeric || model["base_url"] != "http://127.0.0.1:8643/v1" || contextLength != 262144 {
		t.Fatalf("Hermes context or loopback drifted: %+v", model)
	}
	memory := configObject(t, config, "memory")
	if memory["memory_enabled"] != false || memory["user_profile_enabled"] != false || memory["provider"] != "" {
		t.Fatalf("native Hermes memory is enabled: %+v", memory)
	}
}

func assertConfigReadOnly(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"tools.json", "config.yaml"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o444 {
			t.Fatalf("%s is writable by the Hermes process: %o", name, info.Mode().Perm())
		}
	}
}

func TestWriteConfigRejectsUnownedNativeRisk(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		projection thv1.ProjectionResp
		want       string
	}{
		{"unknown native", thv1.ProjectionResp{Native: []string{"not-a-hermes-tool"}}, "unknown native"},
		{"network without owner acceptance", thv1.ProjectionResp{Native: []string{"web_search"}}, "network limits"},
		{"process without owner acceptance", thv1.ProjectionResp{Native: []string{"terminal"}}, "process limits"},
		{"external service without owner acceptance", thv1.ProjectionResp{Native: []string{"discord"}}, "external-service limits"},
		{"inert native", thv1.ProjectionResp{Native: []string{"show_tip"}}, ""},
		{"native memory with explicit risk acceptance", thv1.ProjectionResp{
			Native: []string{"memory"}, NativeAccept: map[string]bool{"memory": true},
		}, "native Hermes memory is disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := WriteConfig(t.TempDir(), tc.projection)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func readJSONFile(t *testing.T, path string) renderedTools {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out renderedTools
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func configObject(t *testing.T, config map[string]any, key string) map[string]any {
	t.Helper()
	out, ok := config[key].(map[string]any)
	if !ok {
		t.Fatalf("config key %s is not an object: %+v", key, config)
	}
	return out
}

func readConfigFile(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
