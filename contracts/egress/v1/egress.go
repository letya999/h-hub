// Package v1 is the authenticated tool egress contract.
package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/secretscan"
)

type CatalogReq struct {
	Query    string `json:"query,omitempty"`
	URL      string `json:"url"`
	Source   string `json:"source,omitempty"`
	Auth     string `json:"auth,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
}

func ValidCatalogQuery(query string) bool {
	return len(query) <= 120 && utf8.RuneCountInString(query) >= 3 && !secretscan.Contains(query)
}

func CatalogOCIAddress(raw string) bool {
	return strings.HasPrefix(raw, "ghcr.io/") || strings.HasPrefix(raw, "docker.io/") || strings.HasPrefix(raw, "quay.io/")
}

type CatalogRecord struct {
	Matches                          []CatalogRecord `json:",omitempty"`
	Source, Name, Version, Publisher string
	Image                            string           `json:",omitempty"`
	Hosts                            []string         `json:",omitempty"`
	RemoteURL                        string           `json:",omitempty"`
	SSE                              *SSEMessages     `json:",omitempty"`
	Endpoints                        []string         `json:",omitempty"`
	Tools                            []string         `json:",omitempty"`
	Configuration                    []CatalogFact    `json:",omitempty"`
	Repository                       *CatalogRevision `json:",omitempty"`
	Provenance                       string
	SourceRenamed, SecretRemoved     bool             `json:",omitempty"`
	Access                           *ConnectorAccess `json:",omitempty"`
	LaunchArgs                       []string         `json:",omitempty"`
	Git                              *wv1.PackageLock `json:",omitempty"`
	OAuth                            *RemoteOAuth     `json:",omitempty"`
}

type CatalogFact struct {
	Name, Role, Property, Source string
	Description, Format          string   `json:",omitempty"`
	Default                      *string  `json:",omitempty"`
	Choices                      []string `json:",omitempty"`
	Required                     bool
	Proposed                     bool `json:",omitempty"`
}

type CatalogRevision struct{ URL, Commit string }

type ImageReq struct {
	Reference string `json:"reference"`
}

type Image struct {
	Reference string   `json:"reference"`
	Argv      []string `json:"argv"`
	WorkDir   string   `json:"work_dir,omitempty"`
}

type RemoteReq struct {
	URL, Inventory, Tool string
	Arguments            json.RawMessage
	DiscoverOAuth        bool                 `json:",omitempty"`
	Authorization        *RemoteAuthorization `json:",omitempty"`
	DispatchProof        string               `json:"dispatch_proof,omitempty"`
	SSE                  *SSEMessages         `json:"sse,omitempty"`
}

type RemoteAuthorization struct {
	Profile *RemoteOAuth     `json:",omitempty"`
	Access  *ConnectorAccess `json:",omitempty"`
	Binding cv1.ConnectorBinding
	Verify  bool
}

type RemoteResp struct {
	Inventory    string
	Schemas      map[string]json.RawMessage
	Descriptions map[string]string `json:",omitempty"`
	ReadOnly     []string          `json:",omitempty"`
	Result       json.RawMessage
	OAuth        *RemoteOAuth         `json:",omitempty"`
	Verification cv1.ConnectorOutcome `json:",omitempty"`
	NeededField  string               `json:",omitempty"`
	Account      string               `json:",omitempty"`
	AccountLabel string               `json:",omitempty"`
}

type RemoteOAuth = cv1.OAuthProfile

const (
	ReadCatalogOp   = "ReadCatalog"
	ResolveImageOp  = "ResolveImage"
	RemoteMCPOp     = "RemoteMCP"
	FetchPackageOp  = "FetchPackage"
	ConnectorReadOp = "ConnectorRead"
)

type Client struct {
	HTTP     *httpapi.Client
	Dispatch DispatchSigner
}

func (c Client) ReadCatalog(ctx context.Context, r CatalogReq) (CatalogRecord, error) {
	var out CatalogRecord
	body, err := json.Marshal(r)
	if err != nil {
		return out, fmt.Errorf("encode catalog request: %w", err)
	}
	err = c.call(ctx, "ReadCatalog", r, &out, fmt.Sprintf("%x", sha256.Sum256(body)))
	return out, err
}

type Package struct {
	Wheel   []byte `json:"wheel,omitempty"`
	Archive []byte `json:"archive,omitempty"`
}

func (p Package) BuildBytes(lock wv1.PackageLock) []byte {
	if lock.Git != nil || lock.MCPB != nil {
		return p.Archive
	}
	return p.Wheel
}

func (c Client) FetchPackage(ctx context.Context, lock wv1.PackageLock) (Package, error) {
	var out Package
	if lock.Git != nil || lock.MCPB != nil {
		limit := int64(2 * wv1.MaxBundleArchive)
		if lock.Git != nil {
			limit = 2 * wv1.MaxGitArchive
		}
		if err := c.HTTP.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: "/v1/" + FetchPackageOp,
			Req: lock, Resp: &out, Limit: limit, Key: lock.Key()}); err != nil {
			return out, fmt.Errorf("fetch reviewed archive: %w", err)
		}
		return out, nil
	}
	err := c.call(ctx, "FetchPackage", lock, &out, lock.Key())
	return out, err
}

func (c Client) ResolveImage(ctx context.Context, r ImageReq) (Image, error) {
	var out Image
	err := c.call(ctx, "ResolveImage", r, &out, r.Reference)
	return out, err
}

func (c Client) RemoteMCP(ctx context.Context, r RemoteReq, key string) (RemoteResp, error) {
	var out RemoteResp
	r.DispatchProof = ""
	proof, err := c.Dispatch.sign(dispatchFrame{RemoteMCPOp, key, r})
	if err != nil {
		return out, err
	}
	r.DispatchProof = proof
	err = c.call(ctx, "RemoteMCP", r, &out, key)
	return out, err
}

func (c Client) call(ctx context.Context, op string, req, resp any, key string) error {
	err := c.HTTP.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: "/v1/" + op,
		Req: req, Resp: resp, Limit: httpapi.MaxBody, Key: key})
	if err != nil {
		return fmt.Errorf("tool egress %s: %w", op, err)
	}
	return nil
}
