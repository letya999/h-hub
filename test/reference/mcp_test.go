package reference

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func TestOfficialRegistrySnapshots(t *testing.T) {
	t.Parallel()
	servers, err := MCP()
	if err != nil || len(servers) != 3 {
		t.Fatalf("reference servers=%d: %v", len(servers), err)
	}
	for _, server := range servers {
		t.Run(server.Target, func(t *testing.T) {
			t.Parallel()
			checkSnapshot(t, server.Snapshot)
		})
	}
}

func TestAcceptanceRecipesValidateAsArtifacts(t *testing.T) {
	t.Parallel()
	recipes := Recipes()
	if len(recipes) != 6 {
		t.Fatalf("acceptance recipes=%d", len(recipes))
	}
	for name, recipe := range recipes {
		if err := (thv1.RecipeArtifact{Recipe: recipe}).Validate(); err != nil {
			t.Fatalf("acceptance recipe %s is not importable: %v", name, err)
		}
	}
}

func checkSnapshot(t *testing.T, snapshot Snapshot) {
	t.Helper()
	raw, err := assets.ReadFile(snapshot.File)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if actual := hex.EncodeToString(sum[:]); actual != snapshot.SHA256 {
		t.Fatalf("snapshot %s has hash %s, expected %s", snapshot.File, actual, snapshot.SHA256)
	}
	var record struct {
		Server struct {
			Name     string
			Version  string
			Packages []json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	name, version := record.Server.Name, record.Server.Version
	if name == "" || version == "" || len(record.Server.Packages) == 0 {
		t.Fatalf("missing publication data in %s", snapshot.File)
	}
	want := "https://registry.modelcontextprotocol.io/v0.1/servers/" + url.PathEscape(name) + "/versions/" + url.PathEscape(version)
	if snapshot.URL != want {
		t.Fatalf("snapshot URL %q, expected %q", snapshot.URL, want)
	}
}

func TestLiveRegistryRecordComparison(t *testing.T) {
	t.Parallel()
	const snapshot = `{"server":{"packages":[{"version":"1.2.3"}]},` +
		`"_meta":{"io.modelcontextprotocol.registry/official":{"status":"active","isLatest":true}}}`
	for _, tc := range []struct {
		name  string
		from  string
		to    string
		match bool
	}{
		{"latest flag", "true", "false", true},
		{"package version", "1.2.3", "1.2.4", false},
		{"publication status", "active", "deprecated", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			updated := strings.Replace(snapshot, tc.from, tc.to, 1)
			if got := sameRegistryRecord(t, []byte(snapshot), []byte(updated)); got != tc.match {
				t.Fatalf("sameRegistryRecord = %t, want %t", got, tc.match)
			}
		})
	}
}

func sameRegistryRecord(t *testing.T, expected, actual []byte) bool {
	t.Helper()
	return reflect.DeepEqual(registryRecord(t, expected), registryRecord(t, actual))
}

func registryRecord(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	if !json.Valid(raw) {
		t.Fatal("invalid registry JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var record map[string]any
	if err := decoder.Decode(&record); err != nil {
		t.Fatal(err)
	}
	// Publishing a newer version changes this flag on older records.
	if metadata, ok := record["_meta"].(map[string]any); ok {
		if official, ok := metadata["io.modelcontextprotocol.registry/official"].(map[string]any); ok {
			delete(official, "isLatest")
		}
	}
	return record
}
