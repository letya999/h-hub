package svc

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const localOAuthOrigin = "http://127.0.0.1:18765"
const localOAuthResource = localOAuthOrigin + "/api/local-mcp"

func TestInstalledLoopbackMCPDiscoversAndRegistersOAuth(t *testing.T) {
	t.Parallel()
	peers, err := ReviewedLocalMCP("analytics=" + localOAuthResource)
	if err != nil || peers[localOAuthResource] != filepath.Join(localMCPDir, "analytics", "mcp.sock") {
		t.Fatalf("local OAuth config: %v %v", peers, err)
	}
	peers[localOAuthResource] = serveLocalHTTP(t, loopbackOAuthFixture(t))
	c := Credentials{Local: peers}
	entry, err := c.readCatalog(t.Context(), ev1.CatalogReq{URL: localOAuthResource})
	if err != nil || entry.RemoteURL != localOAuthResource {
		t.Fatalf("registered resource: %+v %v", entry, err)
	}
	probe, err := c.remoteMCP(t.Context(), ev1.RemoteReq{URL: entry.RemoteURL, DiscoverOAuth: true})
	if err != nil || probe.OAuth == nil || probe.OAuth.Authorization != localOAuthOrigin+"/authorize" {
		t.Fatalf("OAuth discovery through the socket: %+v %v", probe, err)
	}
	req := ev1.OAuthProviderReq{Action: "register", Profile: *probe.OAuth,
		Callback: "http://127.0.0.1:18719" + ev1.OAuthCallbackRoute}
	registered, err := c.remoteOAuthProvider(t.Context(), req)
	if err != nil || registered.ClientID != "socket-client" {
		t.Fatalf("OAuth registration through the socket: %+v %v", registered, err)
	}
	req.Profile.Registration = "http://127.0.0.1:18766/register"
	if _, err := c.remoteOAuthProvider(t.Context(), req); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("registration accepted a different loopback origin: %v", err)
	}
	if _, err := c.remoteMCP(t.Context(), ev1.RemoteReq{URL: localOAuthResource + "/other"}); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("remote MCP accepted an unregistered resource: %v", err)
	}
}

func loopbackOAuthFixture(t *testing.T) http.Handler {
	t.Helper()
	const meta = "/.well-known/oauth-protected-resource/api/local-mcp"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/local-mcp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+localOAuthOrigin+meta+`"`)
		w.WriteHeader(http.StatusUnauthorized)
	})
	mux.HandleFunc(meta, func(w http.ResponseWriter, _ *http.Request) {
		writeLocalOAuthFixture(t, w, http.StatusOK, `{"resource":%q,"authorization_servers":[%q],"scopes_supported":["read"]}`,
			localOAuthResource, localOAuthOrigin)
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		writeLocalOAuthFixture(t, w, http.StatusOK, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"registration_endpoint":%q,"code_challenge_methods_supported":["S256"]}`,
			localOAuthOrigin, localOAuthOrigin+"/authorize", localOAuthOrigin+"/token", localOAuthOrigin+"/register")
	})
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, _ *http.Request) {
		writeLocalOAuthFixture(t, w, http.StatusCreated, `{"client_id":"socket-client","token_endpoint_auth_method":"none","redirect_uris":[%q]}`,
			"http://127.0.0.1:18719"+ev1.OAuthCallbackRoute)
	})
	return mux
}

func writeLocalOAuthFixture(t *testing.T, w http.ResponseWriter, status int, format string, args ...any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		t.Error(err)
	}
}

func TestLocalOAuthConfigRefusesOtherOrigins(t *testing.T) {
	t.Parallel()
	for _, endpoint := range []string{"http://localhost:18765/mcp", "http://127.0.0.1/mcp", localOAuthOrigin + "/mcp?extra=1",
		"http://127.0.0.1:18765@192.168.10.2/mcp", "http://192.168.10.2:18765/mcp", strings.Replace(localOAuthResource, "18765", "99999", 1)} {
		if _, err := ReviewedLocalMCP("analytics=" + endpoint); err == nil {
			t.Errorf("accepted unreviewable local OAuth endpoint %s", endpoint)
		}
	}
}
