package v1

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var peerEnvName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

func ValidPeerEnv(name string) bool { return peerEnvName.MatchString(name) }

// PeerBinding names the single credential variable in the reviewed child.
type PeerBinding struct{ Credential string }

func (p PeerBinding) Valid() bool {
	if p.Credential == "" {
		return true
	}
	names := strings.Split(p.Credential, ",")
	for i, name := range names {
		if !ValidPeerEnv(name) || i > 0 && name <= names[i-1] {
			return false
		}
	}
	return len(names) <= 8
}

const WorkerCredentialHeader = "X-HHub-Worker-Credential"
const WorkerCredentialIssuer = "HHUB_WORKER_CREDENTIAL_ISSUER"

func (p Profile) WorkerCredentialPin() string {
	if p.OCI == nil || p.OCI.PeerEnv == "" {
		return ""
	}
	oci := *p.OCI
	oci.Inventory, oci.ProxyLease, oci.Probe, oci.Tools = "", "", false, nil
	p.OCI = &oci
	raw, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
