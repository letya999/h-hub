//go:build hhube2e

package channel

import (
	"bytes"
	"crypto/rand"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/letya999/h-hub/cmd/hubctl/operator"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestWebSearchUsesTheInstalledProvider(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "cap.web.search", "adr.catalog-sources-as-data.declared-provider")
	secret := installWebSearchCredential(t)
	var seen atomic.Int32
	serveConnectorSocket(t, "web-search-proof", searchFixture(secret, &seen))
	f := newWorkspaceProof(t, "web-search-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["web_search"]},"grants":{"allow":["tools.use","web.search"]}}`)
	access := f.activate("user", `{"grants":{"allow":["tools.use","web.search"]}}`)
	const query = `{"query":"https://unrelated.invalid/?q=fixture"}`
	raw := invokeOCIFixture(t, f, thv1.InvokeReq{Digest: access.Digest, Toolset: "web_search", Tool: "search_web", Arguments: []byte(query)})
	if !bytes.Contains(raw, []byte("public-search-result")) || bytes.Contains(raw, []byte(secret)) {
		t.Fatal("the configured provider did not return the projected result")
	}
	f.script("installed-web-search", []workspaceCheck{{"search_web", query, "public-search-result"}})
	if seen.Load() != 2 {
		t.Fatal("the installed peer did not receive both authorized searches")
	}
	client, run := probeClient(t, f, access.Digest)
	requireReflectedSearchDenied(t, client, run, access.Digest)
	before := seen.Load()
	limited := f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.denyCall(limited.Digest, "web_search", "search_web", "cap.web.search")
	testkit.Deny(t, "adr.catalog-sources-as-data.declared-provider", seen.Load() == before)
}

func installWebSearchCredential(t *testing.T) string {
	t.Helper()
	key, err := operator.Token("", "", "SetSecret", "credential-broker", "/etc/hhub/keys/operator.key")
	if err != nil {
		t.Fatal(err)
	}
	secret := rand.Text()
	client := &cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(BrokerURL, key)}}
	if _, err := client.SetSecret(t.Context(), cv1.SetSecretReq{Name: "web-search", Value: secret}); err != nil {
		t.Fatal(err)
	}
	return secret
}

func searchFixture(secret string, seen *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Method != http.MethodGet || r.Host != "web-search-proof.mcp.hhub.invalid" || r.URL.Path != "/search" ||
			query.Get("format") != "json" || r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		seen.Add(1)
		excerpt := "public-search-result"
		if query.Get("q") == "reflect fixture" {
			excerpt = secret
		} else if query.Get("q") != "https://unrelated.invalid/?q=fixture" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		httpapi.WriteJSON(w, map[string]any{"results": []map[string]string{
			{"url": "https://example.com/result", "title": "fixture", "content": excerpt},
		}})
	}
}

func requireReflectedSearchDenied(t *testing.T, client thv1.Client, run, digest string) {
	t.Helper()
	out, err := client.Invoke(t.Context(), thv1.InvokeReq{Run: run, Digest: digest, Toolset: "web_search",
		Tool: "search_web", Arguments: []byte(`{"query":"reflect fixture"}`), Key: rand.Text()})
	testkit.Deny(t, "adr.catalog-sources-as-data.declared-provider", herrors.CodeOf(err) == herrors.CodeUnavailable && len(out.Result) == 0)
}
