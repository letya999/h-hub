//go:build hhube2e

package channel

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/cmd/hubctl/operator"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestPackageBuildRequiresReviewedLock(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.package-build")
	testkit.Req(t, "adr.package-hosts.reviewed-build")
	client := operatorPackageClient(t)
	req := thv1.RecipeImportReq{Ref: "package:sampleproject-" + Nonce + "@4.0.0", Package: &thv1.PackageRecipe{
		Lock: wv1.PackageLock{
			URL:    "https://files.pythonhosted.org/packages/d7/73/c16e5f3f0d37c60947e70865c255a58dc408780a6474de0523afd0ec553a/sampleproject-4.0.0-py3-none-any.whl",
			SHA256: "c23e447ea90d796d1e645c35c4b2de125040add12a845825546f91c93f391b6b",
			Base:   "docker.io/library/python@sha256:9ef1a599f863231c3d91e941389bfdc4a2d6070557243d54df1a4e57015b960e",
		}, Module: "sample", Tools: []string{"test_tool"},
	}}
	first, err := client.RecipeImport(t.Context(), req)
	if err != nil || !wv1.BuiltPackage(first.Recipe.Packaging.Image) || first.Recipe.Packaging.Lock != req.Package.Lock.Key() {
		t.Fatalf("approved build returned %+v: %v", first.Recipe, err)
	}
	replayed, err := client.RecipeImport(t.Context(), req)
	if err != nil || replayed.Recipe.Digest != first.Recipe.Digest || replayed.Recipe.Packaging.Image != first.Recipe.Packaging.Image {
		t.Fatalf("replayed build returned %+v: %v", replayed.Recipe, err)
	}
	req.Package.Lock.SHA256 = strings.Repeat("0", 64)
	if _, err := client.RecipeImport(t.Context(), req); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("reviewed version accepted a changed lock: %v", err)
	}
	req.Ref = "package:bad-sampleproject-" + Nonce + "@4.0.0"
	if got, err := client.RecipeImport(t.Context(), req); herrors.CodeOf(err) != herrors.CodeConflict || got.Recipe.Packaging.Image != "" {
		t.Fatalf("invalid wheel produced %+v: %v", got.Recipe, err)
	}
	testkit.Deny(t, "sys.package-build", true)
	testkit.Deny(t, "adr.package-hosts.reviewed-build", true)
}

func TestGitPackageBuildsAndRunsThePinnedSource(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.package-hosts.reviewed-build", "adr.connector-recipe-contract.evidenced-recipe")
	const commit = "7fd1a60b01f91b314f59955a4e4d4e80d8edf11d"
	ref := "package:git-source-proof-" + Nonce + "@1.0.0"
	req := thv1.RecipeImportReq{Ref: ref, Package: &thv1.PackageRecipe{
		Lock: wv1.PackageLock{
			URL:    "https://codeload.github.com/octocat/Hello-World/tar.gz/" + commit,
			SHA256: "39a4b97b9d108782fa7466b07160a2c9227a7da07725ad4110c41be6014e4160",
			Base:   "docker.io/library/python@sha256:9ef1a599f863231c3d91e941389bfdc4a2d6070557243d54df1a4e57015b960e",
			Git:    &wv1.GitBuildInput{Commit: commit, BuildArgv: []string{"python3", "-c", `from pathlib import Path; assert Path("README").is_file()`}},
		}, Argv: []string{"/usr/local/bin/python3", "-c", gitReadmeMCP}, Tools: []string{"read_source"},
	}}
	client := operatorPackageClient(t)
	first, err := client.RecipeImport(t.Context(), req)
	if err != nil || first.Recipe.Packaging.Kind != "git" || first.Recipe.Packaging.Commit != commit || !wv1.BuiltPackage(first.Recipe.Packaging.Image) {
		t.Fatalf("Git build has no pinned recipe: %+v, %v", first.Recipe.Packaging, err)
	}
	repeat, err := client.RecipeImport(t.Context(), req)
	if err != nil || repeat.Recipe.Packaging.Image != first.Recipe.Packaging.Image || repeat.Recipe.Digest != first.Recipe.Digest {
		t.Fatalf("replayed Git lock tried to change the image: %+v, %v", repeat.Recipe.Packaging, err)
	}
	req.Ref = "package:bad-git-source-" + Nonce + "@1.0.0"
	req.Package.Lock.SHA256 = strings.Repeat("0", 64)
	if _, err := client.RecipeImport(t.Context(), req); herrors.CodeOf(err) != herrors.CodeConflict {
		t.Fatalf("unverified archive built an image: %v", err)
	}
	checkGitLaunch(t, first.Recipe.Ref(), commit)
	testkit.Deny(t, "adr.package-hosts.reviewed-build", true)
}

func checkGitLaunch(t *testing.T, ref, commit string) {
	t.Helper()
	f := newWorkspaceProof(t, "git-package-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	active := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"tools":{"connectors":["gitsource"]}}`)
	const git = "https://github.com/octocat/Hello-World/tree/"
	client, run := probeClient(t, f, active.Digest)
	args := fmt.Sprintf(`{"recipe":%q,"target":"unreviewed"}`, git+strings.Repeat("a", 40))
	_, err := invokeConnectorTool(t, client, run, active.Digest, "connectors_begin", args)
	testkit.Deny(t, "adr.connector-recipe-contract.evidenced-recipe", herrors.CodeOf(err) == herrors.CodeNotFound)
	f.assertNoRequest(f.cursor)
	input := f.load("connect-git", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"gitsource"}`, ref)}}},
		{ToolResult: `"state":"pending"`, Respond: "Git recipe confirmation pending."},
	})
	f.chat("connect-git", input, ref)
	f.inject("approve-git", "1", f.cursor)
	f.wait("Installing gitsource — connected")
	approveTestConnectorWrite(t, f, active.Digest, "read_source", workspaceCheck{"conn_gitsource_read_source", `{}`, "Hello World"})
	f.script("repo-without-launch", []workspaceCheck{{"connectors_begin",
		`{"recipe":"https://github.com/octocat/Spoon-Knife","target":"unreviewed"}`,
		`"reason":"err.git-launch"`}})
}

const gitReadmeMCP = `import json, sys
from pathlib import Path
for line in sys.stdin:
 r=json.loads(line)
 if 'id' not in r: continue
 m=r['method']
 if m=='initialize':
  result=dict(protocolVersion=r['params']['protocolVersion'],capabilities={'tools':{}},serverInfo={'name':'git','version':'1'})
 elif m=='tools/list':
  result={'tools':[{'name':'read_source','description':'Read Git fixture','inputSchema':{'type':'object'}}]}
 else:
  result={'content':[{'type':'text','text':Path('README').read_text().strip()}]}
 print(json.dumps(dict(jsonrpc='2.0',id=r['id'],result=result)),flush=True)`

func operatorPackageClient(t *testing.T) *thv1.Client {
	t.Helper()
	token, err := operator.Token("", "", "RecipeImport", "tool-hub", "/etc/hhub/keys/operator.key")
	if err != nil {
		t.Fatal(err)
	}
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout("http://tool-hub:9000", token, 3*time.Minute)}}
}
