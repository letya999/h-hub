//go:build hhube2e

package channel

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLegacySSEConnectorUsesReviewedTransport(t *testing.T) {
	t.Parallel()
	testkit.Req(t, recipeEvidence)
	server := mcp.NewServer(&mcp.Implementation{Name: "sse-proof", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "read_marker"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "HTTP+SSE verified"}}}, nil, nil
	})
	serveConnectorSocket(t, "sse-proof", mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return server }, nil))
	ref := "remote:http-sse-" + Nonce + "@1"
	req := thv1.RecipeImportReq{Ref: ref, SSE: &thv1.SSERecipe{
		Endpoint: "https://sse-proof.mcp.hhub.invalid/mcp", Messages: ev1.SSEMessages{Path: "/mcp", Query: "sessionid"},
		Tools: []string{"read_marker"},
	}}
	client := operatorPackageClient(t)
	imported, err := client.RecipeImport(t.Context(), req)
	if err != nil || imported.Recipe.Launch.Transport != "sse" {
		t.Fatalf("import HTTP+SSE recipe: %v", err)
	}
	req.SSE.Messages.Path = "/changed"
	_, err = client.RecipeImport(t.Context(), req)
	testkit.Deny(t, recipeEvidence, herrors.CodeOf(err) == herrors.CodeConflict)
	checkTransportTool(t, ref, "sseproof", "read_marker", "HTTP+SSE verified")
}

func TestMCPBBuildsAndRunsReviewedBundle(t *testing.T) {
	t.Parallel()
	const invariant = "adr.package-hosts.reviewed-build"
	testkit.Req(t, invariant)
	bundle := makeReviewedBundle(t)
	serveConnectorSocket(t, "mcpb-proof", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/mcp" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if _, err := w.Write(bundle); err != nil {
			t.Error(err)
		}
	}))
	ref := "package:mcpb-" + Nonce + "@1"
	client := operatorPackageClient(t)
	req := thv1.RecipeImportReq{Ref: ref, Package: &thv1.PackageRecipe{Tools: []string{"read_source"}, Lock: wv1.PackageLock{
		URL: "https://mcpb-proof.mcp.hhub.invalid/mcp", SHA256: fmt.Sprintf("%x", sha256.Sum256(bundle)),
		Base: cliFixtureImage,
		MCPB: &wv1.MCPBInput{Runtime: "binary", Entry: "server/main"},
	}}}
	imported, err := client.RecipeImport(t.Context(), req)
	if err != nil || imported.Recipe.Source.Kind != "mcpb" || !wv1.BuiltPackage(imported.Recipe.Source.Image) {
		t.Fatalf("import reviewed bundle: %v", err)
	}
	req.Ref = "package:changed-mcpb-" + Nonce + "@1"
	req.Package.Lock.SHA256 = strings.Repeat("0", 64)
	_, err = client.RecipeImport(t.Context(), req)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeConflict)
	checkTransportTool(t, ref, "mcpbproof", "read_source", "MCPB worker verified")
}

func checkTransportTool(t *testing.T, ref, target, tool, marker string) {
	t.Helper()
	f := newWorkspaceProof(t, target+"-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	active := f.activate("user", fmt.Sprintf(`{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"tools":{"connectors":[%q]}}`, target))
	input := f.load("connect-"+target, []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":%q}`, ref, target)}}},
		{ToolResult: `"state":"pending"`, Respond: "Transport review pending."},
	})
	prompt := ref
	if strings.HasPrefix(ref, "remote:") {
		prompt = "Inspect the MCP tools at https://sse-proof.mcp.hhub.invalid/mcp"
	}
	f.chat("connect-"+target, input, prompt)
	f.inject("approve-"+target, "1", f.cursor)
	f.wait("Installing " + target + " — connected")
	approveTestConnectorWrite(t, f, active.Digest, tool, workspaceCheck{thv1.ConnectorToolName(target, tool), "{}", marker})
}

func makeReviewedBundle(t *testing.T) []byte {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "mcpb-proof")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-trimpath", "-ldflags=-s -w", "-o", binary, "../../fixtures/mcpb-stdio")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile MCPB fixture: %v %s", err, out)
	}
	raw, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	var bundle bytes.Buffer
	z := zip.NewWriter(&bundle)
	for _, member := range []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{"manifest.json", []byte(`{"manifest_version":"0.4","server":{"type":"binary","entry_point":"server/main","mcp_config":{"command":"server/main"}}}`), 0o644},
		{"server/main", raw, 0o755},
	} {
		header := &zip.FileHeader{Name: member.name, Method: zip.Deflate}
		header.SetMode(member.mode)
		file, err := z.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(member.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return bundle.Bytes()
}
