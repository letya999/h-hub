package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func DecodeRecipe(raw []byte) (Recipe, error) {
	var recipe Recipe
	if err := json.Unmarshal(raw, &recipe); err != nil {
		return recipe, fmt.Errorf("decode connector recipe: %w", err)
	}
	return recipe, nil
}

// DraftCatalogRecipe converts resolved registry facts into an approval payload.
func DraftCatalogRecipe(source ev1.CatalogRecord, pin ev1.Image) (Recipe, error) {
	recipe := Recipe{Registry: source.Source, Name: source.Name, Version: source.Version, Executor: "mcp"}
	if source.RemoteURL != "" {
		recipe.Executor, recipe.RemoteURL = "remote-mcp", source.RemoteURL
		if source.Access != nil {
			if !source.Access.Valid() || source.Access.RemoteEndpoint != source.RemoteURL {
				return recipe, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
			}
			recipe.Access, recipe.SecretFields = source.Access, strings.Split(source.Access.Fields(), ",")
		}
		return recipe, nil
	}
	recipe.Image, recipe.Argv, recipe.Tools = pin.Reference, pin.Argv, make(map[string]string)
	recipe.WorkDir = pin.WorkDir
	if source.Access != nil {
		if pin.Reference != source.ApprovedPin || source.Access.RemoteEndpoint != "" || !source.Access.Valid() {
			return recipe, herrors.ErrStale
		}
		recipe.Access, recipe.PeerEnv = source.Access, source.PeerEnv
		recipe.Argv = append(recipe.Argv, source.LaunchArgs...)
		recipe.SecretFields = strings.Split(source.Access.Fields(), ",")
	}
	for _, name := range source.Tools {
		if !ValidToolName(name) || recipe.Tools[name] != "" {
			return recipe, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		recipe.Tools[name] = "connectors.manage"
	}
	return recipe, nil
}

func (r Recipe) RemoteAuthorization(binding cv1.ConnectorBinding, verify bool) *ev1.RemoteAuthorization {
	if r.RemoteURL == "" || r.OAuth == nil && r.Access == nil {
		return nil
	}
	return &ev1.RemoteAuthorization{Profile: r.OAuth, Access: r.Access, Binding: binding, Verify: verify}
}

type CatalogDraft struct {
	Recipe    Recipe
	Source    string
	Endpoints []string
}

// ReadCatalogDraft resolves the published metadata and Linux image pin together.
func ReadCatalogDraft(ctx context.Context, client ev1.Client, req ev1.CatalogReq) (CatalogDraft, error) {
	source, err := client.ReadCatalog(ctx, req)
	if err != nil {
		return CatalogDraft{}, fmt.Errorf("resolve connector link: %w", err)
	}
	if len(source.Endpoints) > 0 {
		return CatalogDraft{Source: source.Provenance, Endpoints: source.Endpoints}, nil
	}
	var pin ev1.Image
	if source.Image != "" {
		pin, err = client.ResolveImage(ctx, ev1.ImageReq{Reference: source.Image})
		if err != nil {
			return CatalogDraft{}, fmt.Errorf("resolve connector image: %w", err)
		}
	}
	draft, err := DraftCatalogRecipe(source, pin)
	return CatalogDraft{Recipe: draft, Source: source.Provenance}, err
}

// MatchesCatalogLaunch compares published launch data. An empty tool list
// leaves the inventory already discovered and approved by the owner in place.
func (r Recipe) MatchesCatalogLaunch(candidate Recipe) bool {
	return r.Image == candidate.Image && r.RemoteURL == candidate.RemoteURL && slices.Equal(r.Argv, candidate.Argv) &&
		(r.WorkDir == "" || r.WorkDir == candidate.WorkDir) &&
		r.PeerEnv == candidate.PeerEnv && r.Access.Scope() == candidate.Access.Scope() &&
		(len(candidate.Tools) == 0 || maps.Equal(r.Tools, candidate.Tools))
}

func (r Recipe) WorkerProfile() wv1.Profile {
	oci := &wv1.OCI{Executor: r.Executor, Argv: r.Argv, WorkDir: r.WorkDir, Tools: r.Tools,
		Credential: r.Credential, Probe: r.Executor == "mcp", PeerEnv: r.PeerEnv}
	if r.Access != nil {
		oci.PeerURLEnv, oci.PeerFileEnv, oci.PeerJSONKey = r.Access.PeerURLEnv, r.Access.PeerFileEnv, r.Access.PeerJSONKey
	}
	return wv1.Profile{Image: r.Image, Entrypoint: "/cellinit", Memory: 128 << 20, CPU: 500000000, PIDs: 256,
		OCI: oci}
}

func (r Recipe) VerifyCredential(ctx context.Context, client ev1.Client, binding cv1.ConnectorBinding) (bool, error) {
	key := binding.Request + "-verify"
	if auth := r.RemoteAuthorization(binding, true); auth != nil {
		_, err := client.RemoteMCP(ctx, ev1.RemoteReq{URL: r.RemoteURL, Authorization: auth}, key)
		if err != nil && herrors.CodeOf(err) == herrors.CodeForbidden {
			return false, nil
		}
		return err == nil, err //nolint:wrapcheck // the egress client wraps failures
	}
	if r.Access == nil {
		return false, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	res, err := client.ConnectorRead(ctx, ev1.ConnectorReadReq{Binding: binding, Access: *r.Access, Verify: true}, key)
	if err == nil && (res.Status >= 500 || res.Status == 429 || res.Status >= 300 && res.Status < 400) {
		err = herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	return res.Status == 200, err
}
