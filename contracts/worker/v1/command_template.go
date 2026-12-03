package v1

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// CommandTemplate describes one program and the data its arguments accept.
type CommandTemplate struct {
	Argv          []string        `json:"argv"`
	Parameters    json.RawMessage `json:"parameters"`
	TimeoutMillis int             `json:"timeout_millis"`
	OutputBytes   int             `json:"output_bytes"`
}

type CLIProgram struct {
	Command CommandTemplate `json:"command"`
	Peer    PeerBinding     `json:"peer,omitzero"`
}

var argumentSlot = regexp.MustCompile(`^\{([a-z][a-z0-9_]{0,31})\}$`)

// MarshalJSON stabilizes the schema when a stored JSON object is reordered.
func (p CommandTemplate) MarshalJSON() ([]byte, error) {
	type wire CommandTemplate
	if len(p.Parameters) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(p.Parameters))
		decoder.UseNumber()
		var schema any
		if err := decoder.Decode(&schema); err != nil || decoder.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("invalid command parameter schema JSON")
		}
		canonical, err := json.Marshal(schema)
		if err != nil {
			return nil, fmt.Errorf("canonicalize command parameter schema: %w", err)
		}
		p.Parameters = canonical
	}
	raw, err := json.Marshal(wire(p))
	if err != nil {
		return nil, fmt.Errorf("encode command template: %w", err)
	}
	return raw, nil
}

func (p CommandTemplate) Validate() error {
	schema, err := p.parameterSchema()
	if err != nil || p.TimeoutMillis <= 0 || p.TimeoutMillis > 12000 || p.OutputBytes <= 0 || p.OutputBytes > 64<<10 ||
		!ValidGitProgram(p.Argv) {
		return herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	for _, arg := range p.Argv[1:] {
		if slot := argumentSlot.FindStringSubmatch(arg); slot != nil {
			property := schema.Schema().Properties[slot[1]]
			if property == nil || property.Type != "string" || !slices.Contains(schema.Schema().Required, slot[1]) {
				return herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
			}
		}
	}
	return nil
}

func (p CommandTemplate) parameterSchema() (*jsonschema.Resolved, error) {
	var root jsonschema.Schema
	if len(p.Parameters) == 0 || len(p.Parameters) > 12<<10 || json.Unmarshal(p.Parameters, &root) != nil || root.Type != "object" || len(root.PatternProperties) != 0 {
		return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	additional, err := json.Marshal(root.AdditionalProperties)
	if err != nil || string(additional) != "false" {
		return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	resolved, err := root.Resolve(nil)
	if err != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	return resolved, nil
}

func (p CommandTemplate) Bind(raw json.RawMessage) ([]string, error) {
	schema, err := p.parameterSchema()
	var input map[string]any
	if err != nil || len(p.Argv) == 0 || len(raw) > 16<<10 || json.Unmarshal(raw, &input) != nil || input == nil || schema.Validate(input) != nil {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	argv := slices.Clone(p.Argv)
	for i, arg := range argv[1:] {
		if slot := argumentSlot.FindStringSubmatch(arg); slot != nil {
			value, ok := input[slot[1]].(string)
			if !ok || len(value) > 1024 || strings.ContainsRune(value, '\x00') {
				return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
			}
			argv[i+1] = value
		}
	}
	return argv, nil
}
