package svc

import (
	"fmt"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// catalogAccess is publisher-supplied catalog metadata. It is untrusted input:
// the recipe review is what makes any fact effective for a connection.
type catalogAccess struct {
	Image       string              `json:"image"`
	Pin         string              `json:"pin"`
	Tools       []string            `json:"tools"`
	Args        []string            `json:"args"`
	Aliases     []string            `json:"aliases"`
	Environment []string            `json:"environment"`
	PeerEnv     string              `json:"peer_env"`
	Access      ev1.ConnectorAccess `json:"access"`
	Revision    uint                `json:"revision"`
}

// CatalogRecipes carries only the configured catalog and search origins.
type CatalogRecipes struct {
	Sources ev1.CatalogSources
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
		p, ok := record.Meta.Publisher.Access[pack.Identifier]
		if ok && p.Image == ref && p.valid() {
			return p.record(ref, endpoint), true
		}
	}
	return ev1.CatalogRecord{}, false
}

func (p catalogAccess) valid() bool {
	image, err := imageReference(p.Image)
	pin, pinErr := imageReference(p.Pin)
	return err == nil && pinErr == nil && image.sameRepository(pin) &&
		!strings.Contains(p.Image, "@") && strings.HasPrefix(pin.selector, "sha256:") &&
		p.Access.Valid() && p.validPeer() && len(p.Aliases) <= 16
}

func (p catalogAccess) validPeer() bool {
	binding := wv1.PeerBinding{Credential: p.PeerEnv, URL: p.Access.PeerURLEnv, FileEnv: p.Access.PeerFileEnv, JSONKey: p.Access.PeerJSONKey}
	return binding.UsesProxy() && binding.Valid() && wv1.ValidMCPEnvironment(p.Environment, binding)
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
		return herrors.New(herrors.CodeConflict, "err.connector-pin-mismatch")
	}
	return nil
}

func connectorMissingConfig(fields string) error {
	err := herrors.New(herrors.CodeInvalid, "err.connector-missing-config")
	err.Args = map[string]any{"fields": fields}
	return err
}

func connectorNeedsReview(part string) error {
	err := herrors.New(herrors.CodeInvalid, "err.connector-needs-review")
	err.Args = map[string]any{"part": part}
	return err
}

func connectorUnsupportedProtocol(name string) error {
	err := herrors.New(herrors.CodeInvalid, "err.connector-unsupported-protocol")
	err.Args = map[string]any{"name": name}
	return err
}
