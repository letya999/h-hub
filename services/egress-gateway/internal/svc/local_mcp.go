package svc

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const localMCPDomain = ".mcp.hhub.invalid"
const localMCPDir = "/run/hhub-local-mcp"

type LocalMCP map[string]string

func ReviewedLocalMCP(raw string) (LocalMCP, error) {
	peers := make(LocalMCP)
	if raw == "" {
		return peers, nil
	}
	for entry := range strings.SplitSeq(raw, ",") {
		name, endpoint, explicit := strings.Cut(entry, "=")
		if len(name) > 40 || !toolhiveEntry.MatchString(name) {
			return nil, fmt.Errorf("invalid local MCP name")
		}
		if !explicit {
			endpoint = "https://" + name + localMCPDomain + "/mcp"
		} else if u := cv1.ParseLoopbackOAuthEndpoint(endpoint); u == nil || u.Path == "" || u.Path == "/" {
			return nil, fmt.Errorf("invalid loopback MCP endpoint")
		}
		if peers[endpoint] != "" {
			return nil, fmt.Errorf("duplicate local MCP endpoint")
		}
		peers[endpoint] = filepath.Join(localMCPDir, name, "mcp.sock")
	}
	return peers, nil
}

func localMCPAddress(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (cv1.LocalOAuthOrigin(u) || strings.HasSuffix(strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), localMCPDomain))
}

func (c Credentials) readCatalog(ctx context.Context, r ev1.CatalogReq) (ev1.CatalogRecord, error) {
	catalog := CatalogRecipes{Sources: c.Catalog}
	if r.Query == "" && localMCPAddress(r.URL) {
		return readLocalCatalog(r, c.Local)
	}
	return catalog.readCatalog(ctx, r)
}

func readLocalCatalog(r ev1.CatalogReq, local LocalMCP) (ev1.CatalogRecord, error) {
	if local[r.URL] == "" || r.Source+r.Endpoint != "" {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	if r.Auth == "" {
		return remoteCatalogRecord(r.URL), nil
	}
	return directRemote(r.URL, r.Auth)
}

type localMCPTransport struct{ *http.Transport }

func localTransport(socket string) localMCPTransport {
	dialer := net.Dialer{Timeout: 4 * time.Second}
	return localMCPTransport{&http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dir, err := os.Lstat(filepath.Dir(socket))
			if err != nil || !dir.IsDir() {
				return nil, fmt.Errorf("local MCP directory is missing")
			}
			info, err := os.Lstat(socket)
			if err != nil || info.Mode()&os.ModeSocket == 0 {
				return nil, fmt.Errorf("local MCP socket is missing")
			}
			return dialer.DialContext(ctx, "unix", socket)
		}}}
}

func (t localMCPTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme = "http"
	wrappedValue, operationErr := t.Transport.RoundTrip(r)
	return wrappedValue, herrors.Context("round trip", operationErr)
}
