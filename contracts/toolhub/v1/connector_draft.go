package v1

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func DecodeRecipe(raw []byte) (Recipe, error) {
	var recipe Recipe
	if err := json.Unmarshal(raw, &recipe); err != nil {
		review := herrors.Wrap(herrors.CodeInvalid, "err.connector-needs-review", err)
		review.Args = map[string]any{"part": "recipe"}
		return recipe, review
	}
	return recipe, nil
}

// DraftCatalogRecipe converts resolved registry facts into an approval payload.
func DraftCatalogRecipe(source ev1.CatalogRecord, pin ev1.Image) (Recipe, error) {
	return draftCatalogRecipe(source, pin, nil)
}

func draftCatalogRecipe(source ev1.CatalogRecord, pin ev1.Image, proposed *CatalogVerificationProposal) (Recipe, error) {
	recipe := Recipe{Registry: source.Source, Name: source.Name, Version: source.Version, Launch: RecipeLaunch{Transport: "stdio"},
		Source: RecipeSource{Kind: "oci", URL: cmp.Or(source.Provenance, source.RemoteURL)}}
	if source.RemoteURL != "" {
		return draftRemoteCatalog(recipe, source)
	}
	if err := applySourcePackaging(&recipe, source, &pin); err != nil {
		return recipe, err
	}
	recipe.Source.Image = pin.Reference
	if source.Repository != nil {
		recipe.Source.Commit = source.Repository.Commit
	}
	recipe.Launch = RecipeLaunch{Transport: "stdio", Argv: append(slices.Clone(pin.Argv), source.LaunchArgs...), WorkDir: pin.WorkDir}
	recipe.Network.Hosts = slices.Clone(source.Hosts)
	recipe.Inventory.Tools = make(map[string]string)
	if proposed != nil && proposed.OriginField != "" {
		recipe.Network.Origin = OriginConfig{Field: proposed.OriginField, Suffix: proposed.OriginSuffix}
	}
	if err := applyCatalogAccess(&recipe, source); err != nil {
		return recipe, err
	}
	names := source.Tools
	if len(names) == 0 && proposed != nil {
		names = proposed.Tools
	}
	for _, name := range names {
		if !ValidToolName(name) || recipe.Inventory.Tools[name] != "" {
			return recipe, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		recipe.Inventory.Tools[name] = "connectors.manage"
	}
	return recipe, nil
}

func applyCatalogAccess(r *Recipe, source ev1.CatalogRecord) error {
	if len(source.Configuration) != 0 {
		return applyCatalogConfiguration(r, source)
	}
	if source.Access == nil {
		return nil
	}
	if source.Git == nil || source.Access.Destination.RemoteEndpoint != "" || !source.Access.Valid() {
		return herrors.ErrStale
	}
	r.Account = SecretAccount(source.Access, "")
	return nil
}

func applyCatalogConfiguration(r *Recipe, source ev1.CatalogRecord) error {
	fields, err := catalogLaunchFields(r, source.Configuration)
	if err != nil || len(fields) == 0 {
		return err
	}
	if source.Access == nil {
		return catalogConfigurationRefusal("verification")
	}
	access := *source.Access
	if OriginPending(*r) {
		if !validCatalogOriginField(r, fields[r.Network.Origin.Field], access.Destination.Origin) {
			return catalogConfigurationRefusal("origin")
		}
		delete(fields, r.Network.Origin.Field)
	}
	access.Application.Environment = make(map[string]string, len(fields))
	for name := range fields {
		access.Application.Environment[name] = name
	}
	if !OriginPending(*r) && (!access.CanVerify() || !catalogPeerAllowed(r, access.Destination.Origin)) {
		return catalogConfigurationRefusal("verification")
	}
	req := SecretAccount(&access, "")
	if len(req.Fields) != len(fields) {
		return catalogConfigurationRefusal("fields")
	}
	req.ID = "catalog-http"
	for i := range req.Fields {
		field := &req.Fields[i]
		fact := fields[field.ID]
		field.Required, field.Sensitive, field.Provenance = fact.Required, fact.Role == "secret", fact.Source
	}
	r.Account = req
	return nil
}

func validCatalogOriginField(r *Recipe, fact ev1.CatalogFact, fixed string) bool {
	return fact.Role == "config" && fixed == "" && len(r.Network.Hosts) == 0
}

func catalogLaunchFields(r *Recipe, facts []ev1.CatalogFact) (map[string]ev1.CatalogFact, error) {
	fields := make(map[string]ev1.CatalogFact)
	for _, fact := range facts {
		switch {
		case fact.Property == "packageArguments" && fact.Role == "constant" && fact.Default != nil:
			r.Launch.Argv = append(r.Launch.Argv, fact.Name, *fact.Default)
		case fact.Property == "environmentVariables" || fact.Property == "env" || fact.Property == "secrets":
			if fact.Role == "constant" && fact.Default != nil {
				r.Launch.Environment = append(r.Launch.Environment, fact.Name+"="+*fact.Default)
			} else {
				fields[fact.Name] = fact
			}
		default:
			return nil, catalogConfigurationRefusal(fact.Property)
		}
	}
	slices.Sort(r.Launch.Environment)
	return fields, nil
}

func catalogPeerAllowed(r *Recipe, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return false
	}
	authority := u.Hostname() + ":" + cmp.Or(u.Port(), "443")
	if len(r.Network.Hosts) == 0 {
		r.Network.Hosts = []string{authority}
		return true
	}
	return slices.Contains(r.Network.Hosts, authority)
}

func catalogConfigurationRefusal(part string) error {
	return fmt.Errorf("assemble source configuration: %w", herrors.New(herrors.CodeInvalid, "err.connector-catalog-config").
		With("part", part))
}

func applySourcePackaging(recipe *Recipe, source ev1.CatalogRecord, pin *ev1.Image) error {
	lock := source.Git
	if lock == nil {
		return nil
	}
	if lock.Git == nil || lock.URL != source.Provenance {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	recipe.Source = RecipeSource{URL: recipe.Source.URL, Kind: "git", Lock: lock.Key(), Commit: lock.Git.Commit, Build: lock}
	pin.Argv, pin.WorkDir = nil, wv1.GitSourceDir
	return nil
}

func ResolveReviewedBuild(r *Recipe, raw []byte, build func(wv1.PackageLock) (string, error)) (bool, error) {
	if r.Source.Build == nil || r.Source.Image != "" {
		return false, nil
	}
	saved, err := DecodeRecipe(raw)
	if err != nil {
		return false, fmt.Errorf("read reserved build: %w", err)
	}
	r.Source.Image = saved.Source.Image
	if digest := r.ContentDigest(); digest != saved.ContentDigest() {
		return false, herrors.ErrStale
	} else if r.Source.Image != "" {
		r.Digest = digest
		return false, nil
	}
	image, err := build(*r.Source.Build)
	if err != nil {
		return false, fmt.Errorf("build pinned connector source: %w", err)
	}
	r.Source.Image = image
	r.Digest = r.ContentDigest()
	return true, nil
}

func draftRemoteCatalog(recipe Recipe, source ev1.CatalogRecord) (Recipe, error) {
	recipe.Launch.Transport = "streamable-http"
	recipe.Source = RecipeSource{URL: recipe.Source.URL, Kind: "remote", Endpoint: source.RemoteURL}
	if source.SSE != nil {
		recipe.Launch.Transport, recipe.Launch.SSE = "sse", source.SSE
	}
	if source.Access != nil {
		if !source.Access.Valid() || source.Access.Destination.RemoteEndpoint != source.RemoteURL {
			return recipe, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		recipe.Account = SecretAccount(source.Access, "")
	}
	if source.OAuth != nil {
		if source.Access != nil || source.OAuth.Resource != source.RemoteURL {
			return recipe, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		recipe.SetOAuth(source.OAuth)
	}
	return recipe, nil
}

func (r Recipe) RemoteAuthorization(binding cv1.ConnectorBinding, verify bool) *ev1.RemoteAuthorization {
	if r.Source.Endpoint == "" || !r.supportedAccount() || r.OAuth() == nil && r.Access() == nil {
		return nil
	}
	return &ev1.RemoteAuthorization{Profile: r.OAuth(), Access: r.Access(), Binding: binding, Verify: verify}
}

type CatalogVerificationProposal struct {
	Origin        string              `json:"origin"`
	Path          string              `json:"path"`
	Headers       map[string]string   `json:"headers"`
	Basic         *ev1.ConnectorBasic `json:"basic,omitempty"`
	Tools         []string            `json:"tools,omitempty"`
	AccountKey    string              `json:"account_key"`
	PermissionKey string              `json:"permission_key"`
	Permission    string              `json:"permission"`
	OriginField   string              `json:"origin_field,omitempty"`
	OriginSuffix  string              `json:"origin_suffix,omitempty"`
	Selected      []string            `json:"selected,omitempty"`
	SecretFields  []string            `json:"secret_fields,omitempty"`
}

type ConnectorArgs struct {
	Query    string                       `json:"query"`
	Action   string                       `json:"action"`
	Auth     string                       `json:"auth"`
	Recipe   string                       `json:"recipe"`
	Source   string                       `json:"source"`
	Target   string                       `json:"target"`
	Endpoint string                       `json:"endpoint"`
	Proposal *CatalogVerificationProposal `json:"proposal,omitempty"`
}

func (a ConnectorArgs) ValidSourceOptions(git bool) bool {
	if a.Action == "review" || a.Action == "retire" {
		return !ExternalRecipeSource(a.Recipe) && a.Auth == "" && a.Endpoint == "" && a.Source == ""
	}
	if a.Action != "" {
		return false
	}
	if git {
		return a.Auth == "" && a.Endpoint == "" && a.Source == ""
	}
	return strings.HasPrefix(a.Recipe, "https://") || a.Auth == "" && a.Endpoint == ""
}

func ExternalRecipeSource(key string) bool {
	return strings.Contains(key, "://") || ev1.CatalogOCIAddress(key)
}

// PublishedSourceRecipe finds a reviewed direct endpoint or pinned source before resolution.
func PublishedSourceRecipe(recipes []Recipe, args ConnectorArgs) (Recipe, error) {
	if repo, revision := GitSourceLink(args.Recipe); repo != "" {
		return ReviewedGitRecipe(recipes, repo, revision)
	}
	var found Recipe
	if args.Source == "" && args.Endpoint == "" {
		for _, r := range recipes {
			if !r.matchesDirectSource(args) {
				continue
			}
			if found.Name != "" {
				return Recipe{}, herrors.ErrStale
			}
			found = r
		}
	}
	if found.Name == "" {
		return found, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	return found, nil
}

func (r Recipe) matchesDirectSource(args ConnectorArgs) bool {
	if r.Source.Endpoint != args.Recipe {
		return args.Auth == "" && strings.Contains(args.Recipe, "@sha256:") && r.Source.Image == args.Recipe
	}
	if !r.Compatible() {
		return false
	}
	kind := authKind(r)
	return args.Auth == "" || args.Auth == kind
}

type BeginConnectorResult struct {
	ID        string            `json:"id,omitempty"`
	State     string            `json:"state"`
	Inventory string            `json:"inventory,omitempty"`
	Source    string            `json:"source,omitempty"`
	Endpoints []string          `json:"endpoints,omitempty"`
	Request   string            `json:"request_id,omitempty"`
	Deadline  int64             `json:"deadline,omitempty"`
	Durable   bool              `json:"durable,omitempty"`
	Facts     []ev1.CatalogFact `json:"configuration,omitempty"`
	Hosts     []string          `json:"hosts,omitempty"`
	Reason    string            `json:"reason,omitempty"`
	Error     string            `json:"error,omitempty"`
}

func ConnectorReadyMessage(selection Selection, target string, grants []string) string {
	if !selection.SelectsConnector(target) || !slices.Contains(grants, ConnectorUse) {
		return "channel.connector-unselected"
	}
	return "channel.connector-ready"
}

// SearchCatalog collects public facts over the existing authorized catalog edge.
func SearchCatalog(ctx context.Context, client ev1.Client, query string) []ev1.CatalogRecord {
	if !ev1.ValidCatalogQuery(query) {
		return nil
	}
	out := make(chan []ev1.CatalogRecord, 3)
	for _, source := range []string{"mcp", "toolhive", "docker"} {
		go func() {
			request, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			record, err := client.ReadCatalog(request, ev1.CatalogReq{Source: source, Query: query})
			if err != nil {
				out <- nil
				return
			}
			out <- record.Matches
		}()
	}
	var matches []ev1.CatalogRecord
	for range 3 {
		matches = append(matches, <-out...)
	}
	slices.SortFunc(matches, func(a, b ev1.CatalogRecord) int {
		if (a.Source == "mcp") != (b.Source == "mcp") {
			if a.Source == "mcp" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Source+"/"+a.Name, b.Source+"/"+b.Name)
	})
	return matches
}

// CatalogLookalike detects a matching server stem under a different publisher.
func CatalogLookalike(a, b string) bool {
	x, an, hasA := strings.Cut(strings.ToLower(a), "/")
	y, bn, hasB := strings.Cut(strings.ToLower(b), "/")
	stem := func(s string) string {
		return strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(s, "mcp-"), "-server"), "-mcp")
	}
	return hasA && hasB && x != y && stem(an) != "" && stem(an) == stem(bn)
}

// ReadCatalogDraft resolves the published metadata and Linux image pin together.
func ReadCatalogDraft(ctx context.Context, client ev1.Client, req ev1.CatalogReq, proposed *CatalogVerificationProposal) (ConnectorReview, []string, error) {
	source, err := client.ReadCatalog(ctx, req)
	if err != nil {
		return ConnectorReview{}, nil, fmt.Errorf("resolve connector link: %w", err)
	}
	review := ConnectorReview{Source: source.Provenance, SourceRenamed: source.SourceRenamed, SecretRemoved: source.SecretRemoved,
		Publisher: source.Publisher, Facts: source.Configuration}
	if len(source.Endpoints) > 0 {
		return review, source.Endpoints, nil
	}
	if proposed != nil {
		if !validCatalogVerificationProposal(source, req.Auth, proposed) {
			return review, nil, catalogConfigurationRefusal("verification")
		}
		source.Configuration, err = selectCatalogConfiguration(source.Configuration, proposed)
		if err != nil {
			return review, nil, err
		}
		review.Facts = source.Configuration
		source.Access = &ev1.ConnectorAccess{
			Destination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: proposed.Origin, Paths: []string{proposed.Path}},
			Application: ev1.ConnectorApplication{Headers: proposed.Headers, Basic: proposed.Basic},
			Verification: &ev1.ConnectorVerification{Path: proposed.Path, AccountKey: proposed.AccountKey,
				PermissionKey: proposed.PermissionKey, Permission: proposed.Permission},
		}
	}
	var pin ev1.Image
	if source.Image != "" {
		pin, err = client.ResolveImage(ctx, ev1.ImageReq{Reference: source.Image})
		if err != nil {
			return review, nil, fmt.Errorf("resolve connector image: %w", err)
		}
	}
	review.Recipe, err = draftCatalogRecipe(source, pin, proposed)
	review.ProposedTools = proposed != nil && len(source.Tools) == 0 && len(proposed.Tools) != 0
	return review, nil, err
}

func selectCatalogConfiguration(facts []ev1.CatalogFact, proposal *CatalogVerificationProposal) ([]ev1.CatalogFact, error) {
	subset := len(facts) > 8 || len(proposal.Selected) != 0 || slices.ContainsFunc(facts, func(f ev1.CatalogFact) bool { return f.Proposed })
	selected := []ev1.CatalogFact{}
	for _, fact := range facts {
		if subset && selectableCatalogFact(fact) && !selectedCatalogField(proposal, fact.Name) {
			continue
		}
		if catalogCredentialField(proposal, fact) && fact.Role != "secret" {
			fact.Role, fact.Proposed, fact.Default, fact.Choices = "secret", true, nil, nil
		}
		selected = append(selected, fact)
	}
	if len(selected) == 0 || len(selected) > 8 {
		return nil, catalogConfigurationRefusal("configuration")
	}
	return selected, nil
}

func catalogCredentialField(proposal *CatalogVerificationProposal, fact ev1.CatalogFact) bool {
	return proposal.Basic != nil && proposal.Basic.Password == fact.Name ||
		proposal.Headers["Authorization"] == fact.Name ||
		fact.Proposed && slices.Contains(proposal.SecretFields, fact.Name)
}

func validCatalogVerificationProposal(source ev1.CatalogRecord, auth string, proposal *CatalogVerificationProposal) bool {
	return source.RemoteURL == "" && len(source.Configuration) != 0 && auth == "" &&
		(len(proposal.Headers) != 0) != (proposal.Basic != nil) && len(proposal.Tools) <= 32
}

func selectedCatalogField(proposal *CatalogVerificationProposal, name string) bool {
	return slices.Contains(proposal.Selected, name) || proposal.OriginField == name ||
		slices.Contains(slices.Collect(maps.Values(proposal.Headers)), name) ||
		proposal.Basic != nil && (proposal.Basic.Username == name || proposal.Basic.Password == name)
}

func selectableCatalogFact(f ev1.CatalogFact) bool {
	return f.Proposed || f.Role != "constant" && !f.Required
}

// MatchesCatalogLaunch compares published launch data. An empty tool list
// leaves the inventory already discovered and approved by the owner in place.
func MatchesCatalogLaunch(r, candidate Recipe) bool {
	expected := candidate.Source
	if expected.Build != nil && expected.Image == "" {
		expected.Image = r.Source.Image
	}
	return reflect.DeepEqual(r.Source, expected) && matchesLaunch(r, candidate) &&
		r.Access().Scope() == candidate.Access().Scope() &&
		(len(candidate.Inventory.Tools) == 0 || maps.Equal(r.Inventory.Tools, candidate.Inventory.Tools))
}

func matchesLaunch(r, candidate Recipe) bool {
	return r.Launch.Transport == candidate.Launch.Transport && slices.Equal(r.Launch.Argv, candidate.Launch.Argv) &&
		slices.Equal(r.Launch.Environment, candidate.Launch.Environment) && slices.Equal(r.Network.Hosts, candidate.Network.Hosts) &&
		reflect.DeepEqual(r.Launch.SSE, candidate.Launch.SSE) &&
		(r.Launch.WorkDir == "" || r.Launch.WorkDir == candidate.Launch.WorkDir) && reflect.DeepEqual(r.OAuth(), candidate.OAuth())
}

func (r Recipe) WorkerProfile() wv1.Profile {
	executor := r.Executor()
	oci := &wv1.OCI{Executor: executor, Argv: r.Launch.Argv, WorkDir: r.Launch.WorkDir, Environment: r.Launch.Environment, Tools: r.Inventory.Tools,
		Credential: builtinCredential(r), Probe: executor == "mcp", CredentialEnv: ev1.WorkerEnvironment(r.Access()), Command: r.Launch.CLI}
	const defaultMemory, defaultCPU, defaultPIDs = 128 << 20, 500000000, 256
	return wv1.Profile{Image: r.Source.Image, Entrypoint: "/cellinit", Memory: defaultMemory, CPU: defaultCPU, PIDs: defaultPIDs,
		OCI: oci}
}

func (r Recipe) VerifyCredential(ctx context.Context, client ev1.Client, binding cv1.ConnectorBinding, revision int64) cv1.SettleConnectorFormReq {
	result := verifyCredential(ctx, r, client, binding, fmt.Sprintf("%s-verify-%d", binding.Request, revision))
	result.Binding, result.Revision = binding, revision
	return result
}

func verifyCredential(ctx context.Context, r Recipe, client ev1.Client, binding cv1.ConnectorBinding, key string) cv1.SettleConnectorFormReq {
	if file := r.Launch.File; file != nil {
		out, err := client.FileExec(ctx, ev1.FileExecReq{Binding: binding, Command: *file, Verify: true}, key)
		return cv1.SettleConnectorFormReq{Outcome: ev1.CredentialVerification(out.Verification, err)}
	}
	if ssh := r.Launch.SSH; ssh != nil {
		out, err := client.SSHExec(ctx, ev1.SSHRequest{Binding: binding, Command: *ssh, Verify: true}, key)
		return cv1.SettleConnectorFormReq{Outcome: ev1.CredentialVerification(out.Verification, err)}
	}
	if auth := r.RemoteAuthorization(binding, true); auth != nil {
		out, err := client.RemoteMCP(ctx, ev1.RemoteReq{URL: r.Source.Endpoint, SSE: r.Launch.SSE, Authorization: auth}, key)
		return cv1.SettleConnectorFormReq{Outcome: ev1.CredentialVerification(out.Verification, err),
			Account: out.Account, Field: out.NeededField, AccountLabel: out.AccountLabel}
	}
	access := r.Access()
	if access == nil || !r.supportedAccount() {
		return cv1.SettleConnectorFormReq{Outcome: cv1.ConnectorReviewRequired}
	}
	out, err := client.ConnectorRead(ctx, ev1.ConnectorReadReq{Binding: binding, Access: *access, Verify: true}, key)
	return cv1.SettleConnectorFormReq{Outcome: ev1.CredentialVerification(out.Verification, err),
		Account: out.Account, Field: out.NeededField, AccountLabel: out.AccountLabel}
}

func ProbeRemoteRecipe(ctx context.Context, r Recipe, client ev1.Client, binding cv1.ConnectorBinding, key string) (ev1.RemoteResp, error) {
	auth := r.RemoteAuthorization(binding, false)
	res, err := client.RemoteMCP(ctx, ev1.RemoteReq{URL: r.Source.Endpoint, SSE: r.Launch.SSE,
		DiscoverOAuth: auth == nil && r.Launch.SSE == nil, Authorization: auth}, key)
	if err != nil {
		return res, fmt.Errorf("probe remote connector: %w", err)
	}
	if res.OAuth != nil {
		return res, nil
	}
	if r.Inventory.Digest != "" && r.Inventory.Digest != res.Inventory || !reviewedReads(r.Inventory, res.ReadOnly) {
		return res, herrors.ErrStale
	}
	if r.Launch.SSE != nil && slices.ContainsFunc(slices.Collect(maps.Keys(r.Inventory.Tools)), func(tool string) bool {
		return len(res.Schemas[tool]) == 0
	}) {
		return res, herrors.ErrStale
	}
	return res, nil
}

func CommandSchemas(r Recipe) map[string]json.RawMessage {
	if file := r.Launch.File; file != nil {
		return map[string]json.RawMessage{file.Tool: file.Launch.Parameters}
	}
	if ssh := r.Launch.SSH; ssh != nil {
		return map[string]json.RawMessage{ssh.Tool: ssh.Launch.Parameters}
	}
	if r.Launch.CLI == nil {
		return nil
	}
	schemas := make(map[string]json.RawMessage, len(r.Inventory.Tools))
	for name := range r.Inventory.Tools {
		schemas[name] = r.Launch.CLI.Parameters
	}
	return schemas
}
