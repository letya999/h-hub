//go:build hhube2e

package channel

import (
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

func operatorPackageClient(t *testing.T) *thv1.Client {
	t.Helper()
	token, err := operator.Token("", "", "RecipeImport", "tool-hub", "/etc/hhub/keys/operator.key")
	if err != nil {
		t.Fatal(err)
	}
	return &thv1.Client{T: thv1.HTTP{C: httpapi.NewClientTimeout("http://tool-hub:9000", token, 3*time.Minute)}}
}
