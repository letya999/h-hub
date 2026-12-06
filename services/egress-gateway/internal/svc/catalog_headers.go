package svc

import (
	"net/http"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

type catalogRemoteEntry struct {
	Type, URL string
	Headers   []catalogHeader
}

type catalogInput struct {
	IsRequired, IsSecret bool
}

type catalogHeader struct {
	catalogInput
	Name, Value string
	Variables   map[string]catalogInput
}

func catalogCredential(record ev1.CatalogRecord, auth string) (ev1.CatalogRecord, error) {
	if record.RemoteURL == "" {
		return ev1.CatalogRecord{}, connectorUnsupportedProtocol(auth)
	}
	if access := record.Access; access != nil {
		if auth == "bearer" && access.Headers["Authorization"] != "" || auth == "basic" && access.Basic != nil {
			return record, nil
		}
		return ev1.CatalogRecord{}, connectorMissingConfig(auth)
	}
	result, err := directRemote(record.RemoteURL, auth)
	record.Access, record.OAuth = result.Access, result.OAuth
	return record, err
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
			return nil, connectorMissingConfig("header " + name)
		}
		access.Headers[name] = field
	}
	if !access.Valid() || len(headers) > 8 {
		return nil, connectorMissingConfig("headers")
	}
	return access, nil
}

func (h catalogHeader) credentialField(name string) (string, bool) {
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
	return i.IsSecret && (required || i.IsRequired)
}
