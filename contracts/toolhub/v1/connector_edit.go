package v1

import (
	"encoding/json"
	"fmt"
	"strings"
)

type ConnectorEdit struct {
	ID, Action, Passport, Prior string
	Revision                    int64 `json:",omitempty"`
}

func DecodeConnectorEdit(raw string) (ConnectorEdit, error) {
	var out ConnectorEdit
	id, encoded, ok := strings.Cut(raw, "/")
	if err := json.Unmarshal([]byte(encoded), &out); !ok || err != nil || id != out.ID || id == "" {
		return out, fmt.Errorf("invalid connector edit binding")
	}
	return out, nil
}

func ConnectorEditAllowed(action, state string, hasAccess, hasDraft bool) bool {
	switch action {
	case "retry":
		return state == "pending" || state == "live"
	case "resend":
		return state == "pending" && hasAccess && hasDraft
	case "rotate":
		return state == "live" && hasAccess
	case "restart":
		return state == "live"
	default:
		return false
	}
}
