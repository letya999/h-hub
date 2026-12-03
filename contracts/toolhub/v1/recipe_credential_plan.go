package v1

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

// CredentialPlan binds the form to the approved use. Compatibility excludes launch and transport.
func CredentialPlan(r Recipe, connector string) cv1.ConnectorBindingPlan {
	if len(r.Requirements) != 1 {
		return cv1.ConnectorBindingPlan{}
	}
	requirement, auth := r.Requirements[0], r.auth()
	fields := make([]RecipeField, len(requirement.Fields))
	copy(fields, requirement.Fields)
	for i := range fields {
		fields[i].LabelKey = ""
	}
	shape, err := json.Marshal(struct {
		Kind   string
		Fields []RecipeField
	}{auth.Kind, fields})
	if err != nil {
		panic("encode credential field schema: " + err.Error())
	}
	return cv1.ConnectorBindingPlan{
		Connector: connector, Digest: cmp.Or(r.Digest, r.ContentDigest()), Requirement: requirement.ID,
		Provider: credentialProvider(r), Purpose: fmt.Sprintf("%x", sha256.Sum256(shape)),
		Destination: requirement.Recipient.Destination, Operation: requirement.Recipient.Operation, Consumer: "egress-gateway",
	}
}

func credentialProvider(r Recipe) string {
	if ssh := r.Launch.SSH; ssh != nil {
		return fmt.Sprintf("ssh://%s@%s#%x", ssh.User, ssh.Address(), sha256.Sum256([]byte(ssh.HostKey)))
	}
	if oauth := r.OAuth(); oauth != nil {
		return oauth.Issuer
	}
	if access := r.Access(); access != nil {
		if u, err := url.Parse(access.RemoteEndpoint); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
		return access.Origin
	}
	return ""
}
