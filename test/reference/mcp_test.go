package reference

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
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
