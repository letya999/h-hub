package v1

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var envName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

func ValidEnvName(name string) bool { return envName.MatchString(name) }

// ValidCredentialEnvironment validates the ordered credential variable names.
func ValidCredentialEnvironment(env string) bool {
	if env == "" {
		return true
	}
	names := strings.Split(env, ",")
	for i, name := range names {
		if !ValidEnvName(name) || i > 0 && name <= names[i-1] {
			return false
		}
	}
	return len(names) <= 8
}

const WorkerCredentialHeader = "X-HHub-Worker-Credential"
const WorkerCredentialIssuer = "HHUB_WORKER_CREDENTIAL_ISSUER"

func (p Profile) WorkerCredentialPin() string {
	if p.OCI == nil || p.OCI.CredentialEnv == "" {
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
