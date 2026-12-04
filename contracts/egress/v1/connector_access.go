package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

// ConnectorAccess describes either a reviewed read-only API surface or the
// exact remote MCP endpoint and headers that may receive a credential.
type ConnectorAccess struct {
	Origin         string                        `json:"origin"`
	Probe          string                        `json:"probe"`
	Prefix         string                        `json:"prefix,omitempty"`
	Paths          []string                      `json:"paths"`
	QueryKeys      []string                      `json:"query_keys,omitempty" yaml:"query_keys,omitempty"`
	Headers        map[string]string             `json:"headers"`
	FixedHeaders   map[string]bool               `json:"fixed_headers,omitempty" yaml:"fixed_headers,omitempty"`
	Basic          *ConnectorBasic               `json:"basic,omitempty" yaml:"basic,omitempty"`
	RemoteEndpoint string                        `json:"remote_endpoint,omitempty" yaml:"remote_endpoint,omitempty"`
	PeerURLEnv     string                        `json:"peer_url_env,omitempty" yaml:"peer_url_env,omitempty"`
	PeerFileEnv    string                        `json:"peer_file_env,omitempty" yaml:"peer_file_env,omitempty"`
	PeerJSONKey    string                        `json:"peer_json_key,omitempty" yaml:"peer_json_key,omitempty"`
	Response       string                        `json:"response,omitempty" yaml:"response,omitempty"`
	MTLS           *ConnectorTLS                 `json:"mtls,omitempty" yaml:"mtls,omitempty"`
	Signature      *ConnectorSignature           `json:"signature,omitempty" yaml:"signature,omitempty"`
	Verification   *ConnectorVerification        `json:"verification,omitempty" yaml:"verification,omitempty"`
	Provider       *ConnectorProvider            `json:"provider,omitempty" yaml:"provider,omitempty"`
	FieldText      map[string]ConnectorFieldText `json:"field_text,omitempty" yaml:"field_text,omitempty"`
}

type ConnectorFieldText struct {
	Label cv1.FormText `json:"label" yaml:"label"`
	Help  cv1.FormText `json:"help,omitzero" yaml:"help,omitempty"`
}

type ConnectorProvider struct {
	Name  string   `json:"name" yaml:"name"`
	Hosts []string `json:"hosts" yaml:"hosts"`
}

func (p *ConnectorProvider) valid() bool {
	if p == nil {
		return true
	}
	if !cv1.ValidProviderLabel(p.Name) {
		return false
	}
	for _, host := range p.Hosts {
		if strings.ContainsAny(host, "/:@?#") || cv1.RecipientAuthority("https://"+host) != "https://"+host {
			return false
		}
	}
	return true
}

type ConnectorVerification struct {
	AccountKey         string            `json:"account_key" yaml:"account_key"`
	PermissionKey      string            `json:"permission_key" yaml:"permission_key"`
	Permission         string            `json:"permission" yaml:"permission"`
	MissingFieldHeader string            `json:"missing_field_header,omitempty" yaml:"missing_field_header,omitempty"`
	Skippable          []string          `json:"skippable,omitempty" yaml:"skippable,omitempty"`
	Optional           []string          `json:"optional,omitempty" yaml:"optional,omitempty"`
	SourceRules        map[string]string `json:"source_rules,omitempty" yaml:"source_rules,omitempty"`
}

func (a ConnectorAccess) validVerification() bool {
	v := a.Verification
	if v == nil {
		return true
	}
	return v.valid() && a.validSkippableFields(slices.Concat(v.Skippable, v.Optional)) && a.validSourceRules()
}

func (v ConnectorVerification) valid() bool {
	return connectorQueryKey.MatchString(v.AccountKey) && connectorQueryKey.MatchString(v.PermissionKey) &&
		v.Permission != "" && len(v.Permission) <= 128 &&
		(v.MissingFieldHeader == "" || validConnectorHeader(v.MissingFieldHeader))
}

func (a ConnectorAccess) validSkippableFields(fields []string) bool {
	return cv1.ValidOptionalHeaderFields(a.Headers, fields, a.Basic != nil || a.MTLS != nil || a.Signature != nil)
}

func (a ConnectorAccess) validSourceRules() bool {
	fields := cv1.ConnectorFields(a.Fields())
	for id, rule := range a.Verification.SourceRules {
		if !slices.Contains(fields, id) || rule != "required" && rule != "optional" {
			return false
		}
	}
	return true
}

func (v *ConnectorVerification) MayOmit(field string) bool {
	return v != nil && (slices.Contains(v.Skippable, field) || slices.Contains(v.Optional, field))
}

// ConnectorBasic maps the username and password to two fields in the approved form.
type ConnectorBasic struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

var connectorHeader = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,62}$`)
var connectorPattern = regexp.MustCompile(`^[/a-zA-Z0-9_.\-\*]{1,240}$`)
var connectorQueryKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

const MaxConnectorQuery = 2048
const GitRefsResponse = "git-refs"

func (a ConnectorAccess) ResponseMediaType() string {
	if a.Response == GitRefsResponse {
		return "text/plain"
	}
	return "application/json"
}

func (a ConnectorAccess) Valid() bool {
	fields := a.Fields()
	if fields == "" || cv1.ConnectorFields(fields) == nil || !a.validVerification() || !validConnectorFieldText(a) {
		return false
	}
	if a.RemoteEndpoint != "" {
		return a.validRemote()
	}
	return validLocalConnectorAccess(a)
}

func validLocalConnectorAccess(a ConnectorAccess) bool {
	return a.Provider == nil && ConnectorOrigin(a.Origin) && ConnectorRoute(a.Probe) && a.validPaths() && a.validQueryKeys() &&
		a.validLocalPeer() && len(a.FixedHeaders) == 0 && (a.Response == "" || a.validGitResponse())
}

func validConnectorFieldText(a ConnectorAccess) bool {
	fields := cv1.ConnectorFields(a.Fields())
	for id, text := range a.FieldText {
		if !slices.Contains(fields, id) || !cv1.ValidFormText(text.Label, text.Help) {
			return false
		}
	}
	return true
}

func (a ConnectorAccess) validRemote() bool {
	probe := a.Probe == "" && a.Verification == nil || a.Verification != nil && ConnectorRoute(a.Probe)
	return probe && a.Provider.valid() && a.Origin+a.Prefix+a.PeerURLEnv+a.PeerFileEnv+a.PeerJSONKey == "" &&
		len(a.Paths)+len(a.QueryKeys) == 0 && a.Response == "" && validCredentialEndpoint(a.RemoteEndpoint) && a.validFixedHeaders()
}

// RemoteVerification uses the reviewed operation on the MCP endpoint's origin.
func (a ConnectorAccess) RemoteVerification() (ConnectorAccess, bool) {
	if a.RemoteEndpoint == "" || a.Verification == nil || !a.Valid() {
		return ConnectorAccess{}, false
	}
	endpoint, err := url.Parse(a.RemoteEndpoint)
	if err != nil {
		return ConnectorAccess{}, false
	}
	a.Origin = endpoint.Scheme + "://" + endpoint.Host
	return a, true
}

func (a ConnectorAccess) validGitResponse() bool {
	if a.Response != GitRefsResponse || len(a.Paths) != 2 || len(a.QueryKeys) != 0 {
		return false
	}
	i := slices.IndexFunc(a.Paths, func(path string) bool { return strings.HasSuffix(path, "/info/refs") })
	if i < 0 {
		return false
	}
	refs := a.Paths[i]
	base := strings.TrimSuffix(refs, "/info/refs")
	return base != "" && a.Paths[1-i] == base+"/HEAD" && (a.Verification != nil || a.Probe == refs)
}

func (a ConnectorAccess) validFixedHeaders() bool {
	if len(a.FixedHeaders) > 8 {
		return false
	}
	for name := range a.FixedHeaders {
		if name == "Authorization" || name == "Cookie" || !validConnectorHeader(name) || a.Headers[name] != "" {
			return false
		}
	}
	return true
}

func (a ConnectorAccess) AcceptsRemoteAuth(kind string) bool {
	switch kind {
	case "":
		return true
	case "basic":
		return a.Basic != nil
	case "bearer":
		return a.Headers["Authorization"] != ""
	case "mtls":
		return a.MTLS != nil
	case "signature":
		return a.Signature != nil
	default:
		return false
	}
}

func (a ConnectorAccess) validLocalPeer() bool {
	if a.PeerFileEnv != "" || a.PeerJSONKey != "" {
		return (wv1.PeerBinding{URL: a.PeerURLEnv, FileEnv: a.PeerFileEnv, JSONKey: a.PeerJSONKey}).Valid()
	}
	return a.PeerURLEnv == "" || wv1.ValidPeerEnv(a.PeerURLEnv)
}

func (a ConnectorAccess) validQueryKeys() bool {
	return len(a.QueryKeys) <= 16 && !slices.ContainsFunc(a.QueryKeys, func(key string) bool { return !connectorQueryKey.MatchString(key) })
}

func (a ConnectorAccess) NormalizeQuery(raw string) (string, bool) {
	if len(raw) > MaxConnectorQuery {
		return "", false
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return "", false
	}
	for key := range values {
		if !slices.Contains(a.QueryKeys, key) {
			return "", false
		}
	}
	return values.Encode(), true
}

func validCredentialEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Scheme == "https" && u.RawQuery == "" && !u.ForceQuery &&
		u.Fragment == "" && ConnectorOrigin("https://"+u.Host) && !strings.ContainsAny(raw, "#{}")
}

func (a ConnectorAccess) validPaths() bool {
	if a.Prefix != "" && (!ConnectorRoute(a.Prefix) || a.Prefix == "/") {
		return false
	}
	if len(a.Paths) == 0 || len(a.Paths) > 16 {
		return false
	}
	for _, p := range a.Paths {
		if !connectorPattern.MatchString(p) || !ConnectorRoute(p) {
			return false
		}
	}
	return true
}

func (a ConnectorAccess) Fields() string {
	fields, valid := a.securityFields()
	if !valid {
		return ","
	}
	if basic := a.Basic; basic != nil {
		if basic.Username == "" || basic.Password == "" || basic.Username == basic.Password || a.Headers["Authorization"] != "" {
			return ","
		}
		fields = append(fields, basic.Username, basic.Password)
	}
	for header, field := range a.Headers {
		if !validConnectorHeader(header) || field == "" {
			return ","
		}
		fields = append(fields, field)
	}
	slices.Sort(fields)
	return strings.Join(slices.Compact(fields), ",")
}

func validConnectorHeader(header string) bool {
	switch header {
	case "Host", "Connection", "Content-Length", "Transfer-Encoding", "Proxy-Authorization", "Proxy-Authenticate",
		"Proxy-Connection", "Trailer", "Te", "Upgrade", "Keep-Alive", "Accept", "Content-Type", "Content-Encoding",
		"Accept-Encoding", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id":
		return false
	default:
		return connectorHeader.MatchString(header) && header == http.CanonicalHeaderKey(header)
	}
}

func (a *ConnectorAccess) Scope() string {
	if a == nil {
		return ""
	}
	raw, err := json.Marshal(a)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (a ConnectorAccess) Binds(b cv1.ConnectorBinding) bool {
	return a.Valid() && b.Valid() && b.Scope == a.Scope() && b.Fields == a.Fields()
}

func (a ConnectorAccess) Route(raw string, verify bool) (string, bool) {
	if a.RemoteEndpoint != "" {
		return "", false
	}
	if verify {
		return a.Probe, raw == ""
	}
	if !ConnectorRoute(raw) {
		return "", false
	}
	route, ok := strings.CutPrefix(raw, a.Prefix)
	if !ok || !strings.HasPrefix(route, "/") {
		return "", false
	}
	for _, allowed := range a.Paths {
		if match, err := path.Match(allowed, route); err == nil && match {
			return route, true
		}
	}
	return "", false
}

type ConnectorReadReq struct {
	Binding       cv1.ConnectorBinding
	Access        ConnectorAccess
	Route         string
	Query         string
	Verify        bool
	DispatchProof string `json:"dispatch_proof,omitempty"`
}

func (r ConnectorReadReq) ReviewedRead() (route, query string, ok bool) {
	route, ok = r.Access.Route(r.Route, r.Verify)
	if !ok || !r.Access.Binds(r.Binding) || r.Verify && r.Query != "" {
		return "", "", false
	}
	query, ok = r.Access.NormalizeQuery(r.Query)
	return route, query, ok
}

type ConnectorReadResp struct {
	Status                int
	Body                  json.RawMessage      `json:",omitempty"`
	GitRefs               string               `json:",omitempty"`
	Verification          cv1.ConnectorOutcome `json:",omitempty"`
	NeededField           string               `json:",omitempty"`
	Account, AccountLabel string               `json:",omitempty"`
}

func (c Client) ConnectorRead(ctx context.Context, r ConnectorReadReq, key string) (ConnectorReadResp, error) {
	var out ConnectorReadResp
	r.DispatchProof = ""
	proof, err := c.Dispatch.sign(dispatchFrame{ConnectorReadOp, key, r})
	if err != nil {
		return out, err
	}
	r.DispatchProof = proof
	err = c.call(ctx, "ConnectorRead", r, &out, key)
	return out, err
}
