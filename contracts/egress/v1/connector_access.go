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

// ConnectorAccess pins where credentials go, how Egress applies them, and how access is established.
type ConnectorAccess struct {
	ConnectorDestination `json:"destination" yaml:"destination"`
	ConnectorApplication `json:"application" yaml:"application"`
	Verification         *ConnectorVerification        `json:"verification,omitempty" yaml:"verification,omitempty"`
	Provider             *ConnectorProvider            `json:"provider,omitempty" yaml:"provider,omitempty"`
	FieldText            map[string]ConnectorFieldText `json:"field_text,omitempty" yaml:"field_text,omitempty"`
}

type ConnectorDestination struct {
	Kind           string       `json:"kind"`
	Origin         string       `json:"origin,omitempty"`
	Prefix         string       `json:"prefix,omitempty"`
	Paths          []string     `json:"paths,omitempty"`
	QueryKeys      []string     `json:"query_keys,omitempty" yaml:"query_keys,omitempty"`
	RemoteEndpoint string       `json:"remote_endpoint,omitempty" yaml:"remote_endpoint,omitempty"`
	PeerURLEnv     string       `json:"peer_url_env,omitempty" yaml:"peer_url_env,omitempty"`
	PeerFileEnv    string       `json:"peer_file_env,omitempty" yaml:"peer_file_env,omitempty"`
	PeerJSONKey    string       `json:"peer_json_key,omitempty" yaml:"peer_json_key,omitempty"`
	SSH            *SSHCommand  `json:"ssh,omitempty" yaml:"-"`
	CLI            *FileCommand `json:"cli,omitempty" yaml:"-"`
}

const (
	DestinationRemoteMCP = "remote-mcp"
	DestinationHTTPRead  = "http-read"
	DestinationGit       = "git"
	DestinationSSH       = "ssh"
	DestinationCLI       = "cli"
)

type ConnectorApplication struct {
	Headers      map[string]string   `json:"headers,omitempty"`
	FixedHeaders map[string]bool     `json:"fixed_headers,omitempty" yaml:"fixed_headers,omitempty"`
	PeerHeaders  map[string]string   `json:"peer_headers,omitempty" yaml:"peer_headers,omitempty"`
	Basic        *ConnectorBasic     `json:"basic,omitempty" yaml:"basic,omitempty"`
	MTLS         *ConnectorTLS       `json:"mtls,omitempty" yaml:"mtls,omitempty"`
	Signature    *ConnectorSignature `json:"signature,omitempty" yaml:"signature,omitempty"`
	SSHKey       string              `json:"ssh_key,omitempty" yaml:"-"`
	FileFields   string              `json:"file_fields,omitempty" yaml:"-"`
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
	Path               string            `json:"path,omitempty"`
	ExitZero           bool              `json:"exit_zero,omitempty" yaml:"-"`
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
	return v.validProtectedRead() && a.validSkippableFields(slices.Concat(v.Skippable, v.Optional)) && a.validSourceRules()
}

func (v ConnectorVerification) validProtectedRead() bool {
	return !v.ExitZero && v.AccountKey != v.PermissionKey && ConnectorRoute(v.Path) && connectorQueryKey.MatchString(v.AccountKey) && connectorQueryKey.MatchString(v.PermissionKey) &&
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

func (d ConnectorDestination) Projection() string {
	if d.Kind == DestinationGit {
		return GitRefsResponse
	}
	return ""
}

func (a ConnectorAccess) ResponseMediaType() string {
	if a.Kind == DestinationGit {
		return "text/plain"
	}
	return "application/json"
}

func (a ConnectorAccess) Valid() bool {
	if !a.validDestination() {
		return false
	}
	switch a.Kind {
	case DestinationSSH:
		return a.validCommandAccess(SSHPrivateKeyField, "")
	case DestinationCLI:
		return a.validCommandAccess("", a.CLI.Fields)
	default:
		return a.validHTTPAccess()
	}
}

func (a ConnectorAccess) validHTTPAccess() bool {
	fields := a.Fields()
	if !a.validHTTP(fields) ||
		!a.validVerification() || !validConnectorFieldText(a) {
		return false
	}
	if a.Kind == DestinationRemoteMCP {
		return a.Provider.valid() && a.validFixedHeaders() && len(a.PeerHeaders) == 0
	}
	return a.Provider == nil && len(a.FixedHeaders) == 0 && validPeerHeaders(a.PeerHeaders, a.Headers)
}

func (a ConnectorApplication) validHTTP(fields string) bool {
	return a.SSHKey == "" && a.FileFields == "" && fields != "" && cv1.ConnectorFields(fields) != nil
}

var connectorPublicHeader = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// validPeerHeaders stays a function rather than a method: ConnectorAccess sits
// at the repository's method budget for a single type.
func validPeerHeaders(peer, credential map[string]string) bool {
	for name, value := range peer {
		if name != "Notion-Version" || credential[name] != "" || !connectorPublicHeader.MatchString(value) {
			return false
		}
	}
	return true
}

// SetPeerHeaders carries the reviewed public protocol headers. It never
// carries a credential: validPeerHeaders refuses a name that also names one.
func (a ConnectorApplication) SetPeerHeaders(headers http.Header) {
	for name, value := range a.PeerHeaders {
		headers.Set(name, value)
	}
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

func (a ConnectorAccess) validCommandAccess(sshKey, fileFields string) bool {
	app := a.ConnectorApplication
	return app.SSHKey == sshKey && app.FileFields == fileFields && len(app.Headers)+len(app.FixedHeaders) == 0 &&
		app.Basic == nil && app.MTLS == nil && app.Signature == nil && a.Provider == nil && len(a.FieldText) == 0 &&
		a.Verification != nil && a.Verification.validExit()
}

func (v ConnectorVerification) validExit() bool {
	return v.ExitZero && v.Path+v.AccountKey+v.PermissionKey+v.Permission+v.MissingFieldHeader == "" &&
		len(v.Skippable)+len(v.Optional)+len(v.SourceRules) == 0
}

func (d ConnectorDestination) validDestination() bool {
	if d.Kind == DestinationHTTPRead || d.Kind == DestinationGit {
		return d.validReadDestination()
	}
	if !d.noReadRoutes() {
		return false
	}
	if d.RemoteEndpoint != "" {
		return d.Kind == DestinationRemoteMCP && d.SSH == nil && d.CLI == nil && validCredentialEndpoint(d.RemoteEndpoint)
	}
	return d.validCommandDestination()
}

func (d ConnectorDestination) validCommandDestination() bool {
	switch d.Kind {
	case DestinationSSH:
		return d.CLI == nil && d.SSH != nil && d.SSH.Valid()
	case DestinationCLI:
		return d.SSH == nil && d.CLI != nil && d.CLI.Valid()
	default:
		return false
	}
}

func (d ConnectorDestination) noReadRoutes() bool {
	return d.Origin+d.Prefix+d.PeerURLEnv+d.PeerFileEnv+d.PeerJSONKey == "" && len(d.Paths)+len(d.QueryKeys) == 0
}

func (d ConnectorDestination) validReadDestination() bool {
	return d.SSH == nil && d.CLI == nil && d.RemoteEndpoint == "" && ConnectorOrigin(d.Origin) &&
		d.validPaths() && d.validQueryKeys() && d.validLocalPeer() && (d.Kind != DestinationGit || d.validGitRoutes())
}

// VerificationOrigin keeps remote MCP verification on the reviewed endpoint's origin.
func (d ConnectorDestination) VerificationOrigin() string {
	if d.Kind != DestinationRemoteMCP {
		return d.Origin
	}
	u, err := url.Parse(d.RemoteEndpoint)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// OAuthConnectorAccess applies a profile's access token through the reviewed HTTP plan.
func OAuthConnectorAccess(p RemoteOAuth) ConnectorAccess {
	a := ConnectorAccess{
		ConnectorDestination: ConnectorDestination{Kind: DestinationRemoteMCP, RemoteEndpoint: p.Resource},
		ConnectorApplication: ConnectorApplication{Headers: map[string]string{"Authorization": "value"}},
	}
	if p.VerifyPath != "" || p.VerifyPermission != "" {
		a.Verification = &ConnectorVerification{Path: p.VerifyPath, AccountKey: "account", PermissionKey: "permission", Permission: p.VerifyPermission}
	}
	return a
}

func (a ConnectorAccess) CanVerify() bool {
	return a.Verification != nil && a.Valid()
}

func (d ConnectorDestination) validGitRoutes() bool {
	if len(d.Paths) != 2 || len(d.QueryKeys) != 0 {
		return false
	}
	i := slices.IndexFunc(d.Paths, func(path string) bool { return strings.HasSuffix(path, "/info/refs") })
	if i < 0 {
		return false
	}
	base := strings.TrimSuffix(d.Paths[i], "/info/refs")
	return base != "" && d.Paths[1-i] == base+"/HEAD"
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

func (a ConnectorDestination) validLocalPeer() bool {
	if a.PeerFileEnv != "" || a.PeerJSONKey != "" {
		return (wv1.PeerBinding{URL: a.PeerURLEnv, FileEnv: a.PeerFileEnv, JSONKey: a.PeerJSONKey}).Valid()
	}
	return a.PeerURLEnv == "" || wv1.ValidPeerEnv(a.PeerURLEnv)
}

func (a ConnectorDestination) validQueryKeys() bool {
	return len(a.QueryKeys) <= 16 && !slices.ContainsFunc(a.QueryKeys, func(key string) bool { return !connectorQueryKey.MatchString(key) })
}

func (a ConnectorDestination) NormalizeQuery(raw string) (string, bool) {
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
	// Egress requires an installed socket for the mock loopback endpoint.
	if cv1.ParseLoopbackOAuthEndpoint(raw) != nil {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Scheme == "https" && u.RawQuery == "" && !u.ForceQuery &&
		u.Fragment == "" && ConnectorOrigin("https://"+u.Host) && !strings.ContainsAny(raw, "#{}")
}

func (a ConnectorDestination) validPaths() bool {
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

func (a ConnectorApplication) httpFields() string {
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

func (a ConnectorAccess) Fields() string {
	switch a.Kind {
	case DestinationSSH:
		return a.SSHKey
	case DestinationCLI:
		return a.FileFields
	default:
		return a.httpFields()
	}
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
	if a.Kind == DestinationSSH && a.SSH != nil {
		return a.SSH.Scope()
	}
	if a.Kind == DestinationCLI && a.CLI != nil {
		return a.CLI.Scope()
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (a ConnectorAccess) Binds(b cv1.ConnectorBinding) bool {
	return a.Valid() && b.Valid() && b.Scope == a.Scope() && b.Fields == a.Fields()
}

func (a ConnectorAccess) Route(raw string, verify bool) (string, bool) {
	if a.Kind != DestinationHTTPRead && a.Kind != DestinationGit {
		return "", false
	}
	if verify {
		if a.Verification == nil {
			return "", false
		}
		return a.Verification.Path, raw == ""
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
