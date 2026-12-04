package svc

import (
	"context"
	"fmt"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type catalogAccess ev1.DeclaredAccess

// CatalogRecipes holds the installation's reviewed, secret-free OCI access data.
type CatalogRecipes struct {
	Sources    ev1.CatalogSources
	references map[string]catalogAccess
	remotes    map[string]ev1.ConnectorAccess
	logins     map[string]*ev1.RemoteOAuth
}

func catalogWithReview(sources ev1.CatalogSources, declared []ev1.DeclaredAccess) (CatalogRecipes, error) {
	out := CatalogRecipes{Sources: sources, references: make(map[string]catalogAccess), remotes: make(map[string]ev1.ConnectorAccess),
		logins: make(map[string]*ev1.RemoteOAuth)}
	for i, access := range declared {
		if err := addDeclaredAccess(out, catalogAccess(access)); err != nil {
			return out, fmt.Errorf("connector access recipe %d: %w", i+1, err)
		}
	}
	return out, nil
}

func addDeclaredAccess(c CatalogRecipes, p catalogAccess) error {
	switch {
	case p.OAuth != nil:
		if !p.validLogin() || c.logins[p.Source] != nil {
			return fmt.Errorf("invalid registered OAuth profile")
		}
		c.logins[p.Source] = p.OAuth
		return nil
	case strings.HasPrefix(p.Source, "https://codeload.github.com/"):
		return nil // Git rows are validated against the resolved archive.
	case p.Access.RemoteEndpoint != "":
		return c.addRemote(p)
	}
	_, source, err := catalogEntry(p.Source)
	if err != nil || !p.valid() {
		return fmt.Errorf("invalid connector access recipe")
	}
	p.Source = source
	return c.add(p)
}

func (p catalogAccess) validLogin() bool {
	return p.Source == p.OAuth.Resource && approvedOAuthProfile(*p.OAuth) &&
		p.Image+p.Pin+p.Access.Origin+p.Access.RemoteEndpoint == "" && p.GitBuild == nil &&
		p.OAuth.VerifyPath != "" && len(p.Environment) == 0
}

func (c CatalogRecipes) addRemote(p catalogAccess) error {
	if !ev1.DeclaredAccess(p).ValidRemote() {
		return fmt.Errorf("invalid remote access declaration")
	}
	if _, exists := c.remotes[p.Source]; exists {
		return fmt.Errorf("duplicate remote access declaration")
	}
	c.remotes[p.Source] = p.Access
	return nil
}

func (c CatalogRecipes) applyRemoteAccess(r ev1.CatalogReq, record ev1.CatalogRecord) (ev1.CatalogRecord, error) {
	if login := c.logins[record.RemoteURL]; login != nil {
		if r.Auth != "" && r.Auth != "oauth" || record.Access != nil || record.OAuth != nil {
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
		}
		record.OAuth = login
		record.Version = record.Version[:min(50, len(record.Version))] + "+oauth." + login.Scope()[:16]
		return record, nil
	}
	declared, ok := c.remotes[record.RemoteURL]
	if !ok {
		return record, nil
	}
	if !declared.AcceptsRemoteAuth(r.Auth) {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	record.Access = &declared
	record.Version = record.Version[:min(50, len(record.Version))] + "+access." + declared.Scope()[:16]
	return record, nil
}

func (c CatalogRecipes) add(p catalogAccess) error {
	image, _ := p.taggedImage()
	for _, ref := range append([]string{p.Image, p.Pin}, p.Aliases...) {
		alias, _, _ := strings.Cut(ref, ":")
		if ref != p.Pin && (alias != image || !isImageAlias(ref, image)) {
			return fmt.Errorf("alias must identify the same OCI image")
		}
		if _, exists := c.references[ref]; exists {
			return fmt.Errorf("duplicate OCI reference")
		}
		c.references[ref] = p
	}
	return nil
}

func isImageAlias(ref, image string) bool {
	if ref == image {
		return true
	}
	_, err := imageReference(ref)
	return err == nil
}

func (p catalogAccess) valid() bool {
	image, err := imageReference(p.Image)
	pin, pinErr := imageReference(p.Pin)
	return err == nil && pinErr == nil && image.sameRepository(pin) &&
		!strings.Contains(p.Image, "@") && strings.HasPrefix(pin.selector, "sha256:") &&
		p.GitBuild == nil && p.Access.Valid() && p.validPeer() &&
		len(p.Aliases) <= 16
}

func (p catalogAccess) validPeer() bool {
	binding := wv1.PeerBinding{Credential: p.PeerEnv, URL: p.Access.PeerURLEnv, FileEnv: p.Access.PeerFileEnv, JSONKey: p.Access.PeerJSONKey}
	return binding.UsesProxy() && binding.Valid() && wv1.ValidMCPEnvironment(p.Environment, binding)
}

func (c CatalogRecipes) readKnownImage(ctx context.Context, p catalogAccess, ref string) (ev1.CatalogRecord, error) {
	record, err := c.readPublishedCatalog(ctx, p.Source, "")
	if err != nil {
		return record, err
	}
	if _, err := imageReference(ref); err != nil {
		ref = p.Image
	}
	return matchCatalogImage(ctx, record, ref, resolveImage)
}

func (c CatalogRecipes) reviewedPackage(record catalogServer, endpoint string) (ev1.CatalogRecord, bool) {
	for _, pack := range record.Packages {
		if pack.RegistryType != "oci" || pack.Transport.Type != "stdio" {
			continue
		}
		ref, err := pack.image()
		if err != nil {
			continue
		}
		p, ok := c.references[ref]
		if !ok {
			p, ok = record.Meta.Publisher.Access[pack.Identifier]
			ok = ok && p.Image == ref && p.valid()
		}
		if ok {
			return p.record(ref, endpoint), true
		}
	}
	return ev1.CatalogRecord{}, false
}

func (p catalogAccess) record(ref, endpoint string) ev1.CatalogRecord {
	name, version := p.taggedImage()
	if p.Revision != 0 {
		version += fmt.Sprintf("+hhub.%d", p.Revision)
	}
	return ev1.CatalogRecord{Source: "oci", Name: name, Version: version, Image: ref,
		ApprovedPin: p.Pin, Provenance: endpoint, Tools: p.Tools, LaunchArgs: p.Args, LaunchEnv: p.Environment, Access: &p.Access, PeerEnv: p.PeerEnv}
}

func (p catalogAccess) taggedImage() (string, string) {
	name, version, _ := strings.Cut(p.Image, ":")
	return name, version
}

func requireReviewedPin(record ev1.CatalogRecord) error {
	if record.ApprovedPin != "" && record.Image != record.ApprovedPin {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	return nil
}
