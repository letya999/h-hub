package backend

import (
	"crypto/sha256"
	"fmt"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestOfflinePackageRejectsUnreviewedWheel(t *testing.T) {
	t.Parallel()
	proofs := []string{"sys.package-build", "adr.package-hosts.reviewed-build"}
	testkit.Req(t, "sys.package-build")
	testkit.Req(t, "adr.package-hosts.reviewed-build")
	const base = "docker.io/library/python@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	lock := wv1.PackageLock{URL: "https://files.pythonhosted.org/packages/some/example-1-py3-none-any.whl",
		SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("reviewed wheel bytes"))), Base: base}
	for _, lock := range []wv1.PackageLock{lock, {URL: lock.URL, Base: base}} {
		// The zero engine cannot accept requests. Refusal must precede all Docker operations.
		if image, err := BuildPackage(t.Context(), nil, lock, []byte("changed wheel bytes")); err == nil || image != "" {
			t.Fatalf("unreviewed wheel yielded an image: %q, %v", image, err)
		}
	}
	for _, proof := range proofs {
		testkit.Deny(t, proof, true)
	}
}
