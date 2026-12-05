package v1

import (
	"path"
	"regexp"
	"strings"
)

var peerEnvName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

func ValidPeerEnv(name string) bool { return peerEnvName.MatchString(name) }

// PeerBinding names the environment variables the connector credential
// lease fills at launch. The values arrive through the slot credential
// file; the container never sees a placeholder.
type PeerBinding struct {
	// Credential is a sorted, comma-separated list of environment names.
	Credential string
}

func (p PeerBinding) Credentials() []string {
	if p.Credential == "" {
		return nil
	}
	return strings.Split(p.Credential, ",")
}

func (p PeerBinding) Valid() bool {
	fields := p.Credentials()
	if len(fields) > 8 {
		return false
	}
	previous := ""
	for _, field := range fields {
		if field <= previous || !ValidPeerEnv(field) {
			return false
		}
		previous = field
	}
	return true
}

// CredentialEnvFile is the slot-local path the credential lease values are
// delivered through, scoped to the worker exactly like its socket. tool-hub
// writes it before the first use; cellinit reads it when the connector
// process starts and the file is gone with the activation.
func CredentialEnvFile(workerSocket string) string {
	return path.Join(path.Dir(workerSocket), "credential-env")
}
