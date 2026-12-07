package v1

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	channelv1 "github.com/letya999/h-hub/contracts/channel/v1"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	"github.com/letya999/h-hub/shared/locale"
)

func CredentialFormDefinition(r Recipe, groups [][]string) cv1.FormDefinition {
	out := cv1.FormDefinition{Groups: groups, AccountProof: r.Access() != nil && r.Access().CanVerify(),
		Recipient: credentialFormRecipient(r.Access())}
	if oauth := r.OAuth(); oauth != nil {
		out.AccountProof = ev1.OAuthConnectorAccess(*oauth).CanVerify()
		out.Methods = []string{"authorization-code"}
		if oauth.DeviceAuthorization != "" {
			out.Methods = append(out.Methods, "device")
		}
	}
	if r.Account != nil {
		out.Fields = slices.Clone(r.Account.Fields)
	}
	if !out.ValidGroups() {
		out.Groups = nil
	}
	return out
}

func credentialFormRecipient(access *ev1.ConnectorAccess) cv1.FormRecipient {
	if access == nil {
		return cv1.FormRecipient{}
	}
	if access.Destination.AccountOrigin {
		return cv1.FormRecipient{Authority: cv1.RecipientAuthority(access.Destination.Origin), Confirm: true}
	}
	if access.Destination.RemoteEndpoint == "" {
		return cv1.FormRecipient{}
	}
	out := cv1.FormRecipient{Authority: cv1.RecipientAuthority(access.Destination.RemoteEndpoint), Confirm: true}
	if provider := access.Provider; provider != nil {
		out.Provider = provider.Name
		u, err := url.Parse(access.Destination.RemoteEndpoint)
		out.Confirm = err != nil || !slices.Contains(provider.Hosts, cv1.FormHostname(u))
	}
	return out
}

func (r ConnectorReview) FormDelivery(b cv1.ConnectorBinding, connector, conversation string, deadline int64, lang locale.Lang) channelv1.DeliverRequestReq {
	key := "channel.credential-form"
	oauth := r.Recipe.OAuth()
	if oauth != nil {
		key = "channel.connector-oauth-form"
	}
	definition := CredentialFormDefinition(r.Recipe, nil)
	definition.Screens = definition.StandardScreens(oauth != nil)
	if definition.AccountProof {
		definition.PriorAccount = r.Rotates
	}
	return channelv1.DeliverRequestReq{Request: channelv1.CredentialFormPrefix + b.Request,
		Owner: b.Owner, Kind: channelv1.CredentialFormKind, Prompt: locale.T(lang, key), Deadline: deadline,
		Conversation: conversation, Form: &b, OAuth: oauth, FormPlan: CredentialPlan(r.Recipe, connector, r.Target), FormDefinition: definition}
}

func BrowserConfirmationDelivery(b cv1.ConnectorBinding, pair *cv1.BrowserPairing, conversation string, lang locale.Lang) channelv1.DeliverRequestReq {
	if pair == nil || !pair.Valid() {
		return channelv1.DeliverRequestReq{}
	}
	return channelv1.DeliverRequestReq{
		Request: channelv1.BrowserPairingPrefix + pair.ID, Owner: b.Owner, Conversation: conversation,
		Kind: channelv1.BrowserPairingKind, Form: &b, Pairing: pair, Deadline: pair.ExpiresAt,
		Prompt:  locale.T(lang, "form.pair-label"),
		Options: []string{locale.T(lang, "form.pair-confirm"), locale.T(lang, "form.pair-deny")},
	}
}

func FirstAccountDelivery(b cv1.ConnectorBinding, review *cv1.FirstAccountReview, conversation string, lang locale.Lang) channelv1.DeliverRequestReq {
	return channelv1.DeliverRequestReq{
		Request: channelv1.FirstAccountReviewPrefix + review.ID, Owner: b.Owner, Conversation: conversation,
		Kind: channelv1.FirstAccountReviewKind, Form: &b, AccountReview: review, Deadline: review.ExpiresAt,
		Prompt:  locale.T(lang, "form.first-account", "account", review.Label),
		Options: []string{locale.T(lang, "form.wrong-account")},
	}
}

// CredentialPlan binds the form to the approved use. Compatibility excludes launch and transport.
func CredentialPlan(r Recipe, connector, target string) cv1.ConnectorBindingPlan {
	if r.Account == nil {
		return cv1.ConnectorBindingPlan{}
	}
	req := r.Account
	fields := slices.Clone(req.Fields)
	for i := range fields {
		fields[i].Label, fields[i].Help = cv1.FormText{}, cv1.FormText{}
	}
	shape, err := json.Marshal(struct {
		Kind   string
		Fields []cv1.FormField
	}{authKind(r), fields})
	if err != nil {
		panic("encode credential field schema: " + err.Error())
	}
	destination, operation, _ := credentialRecipient(r)
	return cv1.ConnectorBindingPlan{
		Connector: connector, Target: target, Digest: cmp.Or(r.Digest, r.ContentDigest()), Requirement: req.ID,
		Provider: credentialProvider(r), Purpose: fmt.Sprintf("%x", sha256.Sum256(shape)),
		Destination: destination, Operation: operation, Consumer: "egress-gateway",
		Capabilities: credentialCapabilities(r), WorkerPin: r.WorkerProfile().WorkerCredentialPin(),
	}
}

func credentialCapabilities(r Recipe) string {
	capabilities := make([]string, 0, len(r.Inventory.Tools))
	for _, value := range r.Inventory.Tools {
		capabilities = append(capabilities, connectorToolGrant(value))
	}
	slices.Sort(capabilities)
	return strings.Join(slices.Compact(capabilities), ",")
}

func PinConnectorBinding(b cv1.ConnectorBinding, connector, target string, draft []byte) cv1.ConnectorBinding {
	recipe, err := DecodeRecipe(draft)
	if err == nil {
		b.Pin = CredentialPlan(recipe, connector, target).Pin()
	}
	return b
}

func ConnectorOperationBinding(r Recipe, b cv1.ConnectorBinding, tool string) cv1.ConnectorBinding {
	b.Capability = connectorToolGrant(r.Inventory.Tools[tool])
	return b
}

func credentialProvider(r Recipe) string {
	if file := r.Launch.File; file != nil {
		return file.Recipient()
	}
	if ssh := r.Launch.SSH; ssh != nil {
		return fmt.Sprintf("ssh://%s@%s#%x", ssh.User, ssh.Address(), sha256.Sum256([]byte(ssh.HostKey)))
	}
	if oauth := r.OAuth(); oauth != nil {
		return oauth.Issuer
	}
	if access := r.Access(); access != nil {
		if u, err := url.Parse(access.Destination.RemoteEndpoint); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
		return access.Destination.Origin
	}
	return ""
}
