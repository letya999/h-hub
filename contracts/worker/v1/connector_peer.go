package v1

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"strings"
)

const PeerLoopback = "127.0.0.1:18760"

var peerEnvName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
var peerJSONKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

func ValidPeerEnv(name string) bool { return peerEnvName.MatchString(name) }

// PeerBinding names the credential placeholders and the optional bridge URL.
type PeerBinding struct {
	// Credential is a sorted, comma-separated list of environment names.
	Credential, URL  string
	FileEnv, JSONKey string
}

func (p PeerBinding) Credentials() []string {
	if p.Credential == "" {
		return nil
	}
	return strings.Split(p.Credential, ",")
}

func (p PeerBinding) Valid() bool {
	fields := p.Credentials()
	if len(fields) > 8 || p.URL != "" && (!ValidPeerEnv(p.URL) || len(fields) == 0 && p.FileEnv == "") {
		return false
	}
	if !p.validFileBinding() {
		return false
	}
	previous := ""
	for _, field := range fields {
		if field <= previous || field == p.URL || field == p.FileEnv || !ValidPeerEnv(field) {
			return false
		}
		previous = field
	}
	return true
}

func (p PeerBinding) validFileBinding() bool {
	if p.FileEnv == "" {
		return p.JSONKey == ""
	}
	return ValidPeerEnv(p.FileEnv) && p.URL != "" && p.URL != p.FileEnv &&
		(p.JSONKey == "" || peerJSONKey.MatchString(p.JSONKey))
}

func (p PeerBinding) UsesProxy() bool { return p.Credential != "" || p.FileEnv != "" }

// PeerBridgeSocket is scoped to the same slot and key as the MCP stream.
func PeerBridgeSocket(workerSocket, key string) string {
	digest := sha256.Sum256([]byte(key))
	return path.Join(path.Dir(workerSocket), fmt.Sprintf("peer-%x", digest[:12]))
}
