package svc

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type catalogRemoteEntry struct {
	Type, URL string
	Headers   []catalogHeader
}

type catalogInput struct {
	IsRequired, IsSecret bool
	Default              json.RawMessage
}

type catalogHeader struct {
	catalogInput
	Name, Value string
	Variables   map[string]catalogInput
}

func (c CatalogRecipes) readCatalogSelection(ctx context.Context, r ev1.CatalogReq) (ev1.CatalogRecord, error) {
	if r.Auth != "" && r.Auth != "bearer" && r.Auth != "basic" || r.Source != "" {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if _, _, err := catalogEntry(r.URL); err != nil {
		if r.Endpoint != "" {
			return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return directRemote(r.URL, r.Auth)
	}
	record, err := c.readPublishedCatalog(ctx, r.URL, r.Endpoint)
	if err != nil || r.Auth == "" || len(record.Endpoints) > 0 {
		return record, err
	}
	return catalogCredential(record, r.Auth)
}

func catalogCredential(record ev1.CatalogRecord, auth string) (ev1.CatalogRecord, error) {
	if record.RemoteURL == "" {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	if access := record.Access; access != nil {
		if auth == "bearer" && access.Headers["Authorization"] != "" || auth == "basic" && access.Basic != nil {
			return record, nil
		}
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	result, err := directRemote(record.RemoteURL, auth)
	result.Provenance = record.Provenance
	result.SSE = record.SSE
	return result, err
}

func remoteCatalogAccess(endpoint string, headers []catalogHeader) (*ev1.ConnectorAccess, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	access := &ev1.ConnectorAccess{ConnectorDestination: ev1.ConnectorDestination{Kind: ev1.DestinationRemoteMCP, RemoteEndpoint: endpoint},
		ConnectorApplication: ev1.ConnectorApplication{Headers: make(map[string]string)}}
	for _, h := range headers {
		name := http.CanonicalHeaderKey(h.Name)
		field, ok := h.credentialField(name)
		if !ok || access.Headers[name] != "" {
			return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
		}
		access.Headers[name] = field
	}
	if !access.Valid() || len(headers) > 8 {
		return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	return access, nil
}

func (h catalogHeader) credentialField(name string) (string, bool) {
	if len(h.Default) != 0 {
		return "", false
	}
	if name == "Authorization" && h.Value == "" {
		name = "api_key"
	}
	if h.Value == "" {
		return name, h.requiredSecret(false) && len(h.Variables) == 0
	}
	return h.secretTemplate(name)
}

func (h catalogHeader) secretTemplate(header string) (string, bool) {
	prefix := "{"
	if header == "Authorization" {
		prefix = "Bearer {"
	}
	value, start := strings.CutPrefix(h.Value, prefix)
	field, end := strings.CutSuffix(value, "}")
	input, ok := h.Variables[field]
	return field, start && end && ok && len(h.Variables) == 1 && input.requiredSecret(h.IsRequired)
}

func (i catalogInput) requiredSecret(required bool) bool {
	return i.IsSecret && len(i.Default) == 0 && (required || i.IsRequired)
}
