package svc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func verifyReviewedAccess(ctx context.Context, client *http.Client, access ev1.ConnectorAccess, fields map[string]string) (ev1.ConnectorReadResp, error) {
	var out ev1.ConnectorReadResp
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	call := connectorRead{origin: access.VerificationOrigin(), route: access.Verification.Path, headers: make(http.Header)}
	access.SetPeerHeaders(call.headers)
	if outcome := connectorPermissionChallenge(ctx, client, call, access.MTLS); outcome != "" {
		out.Verification = outcome
		return out, nil
	}
	bound, err := connectorSecurityClient(client, access, fields)
	if err != nil {
		out.Verification = cv1.ConnectorRejected
		return out, nil
	}
	headers, secrets, err := connectorCredentialHeaders(access, fields)
	if err != nil {
		out.Verification = cv1.ConnectorRejected
		return out, nil
	}
	headers.Set("Accept", "application/json")
	call.headers = headers
	out, err = checkReviewedPermission(ctx, bound, call, access.Verification, fields)
	out.AccountLabel = providerAccountLabel(out.AccountLabel, secrets)
	return out, err
}

func connectorPermissionChallenge(ctx context.Context, client *http.Client, call connectorRead, profile *ev1.ConnectorTLS) cv1.ConnectorOutcome {
	if profile != nil {
		var err error
		client, err = connectorTLSClient(client, *profile, nil)
		if err != nil {
			return cv1.ConnectorUnavailable
		}
	}
	resp, err := requestConnectorPeer(ctx, client, call)
	if err != nil {
		if profile != nil && errors.Is(err, errConnectorCertificateRequired) {
			return ""
		}
		return cv1.ConnectorUnavailable
	}
	defer resp.Body.Close() //nolint:errcheck // no caller uses this response body
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ""
	}
	return cv1.ConnectorReviewRequired
}

func checkReviewedPermission(ctx context.Context, client *http.Client, call connectorRead, policy *ev1.ConnectorVerification,
	fields map[string]string) (ev1.ConnectorReadResp, error) {
	out := ev1.ConnectorReadResp{Verification: cv1.ConnectorUncertain}
	resp, err := requestConnectorPeer(ctx, client, call)
	if err != nil {
		return out, nil
	}
	defer resp.Body.Close() //nolint:errcheck // no caller uses this response body
	out.Status = resp.StatusCode
	switch resp.StatusCode {
	case http.StatusOK:
		out.Verification, out.Account, out.AccountLabel = verifiedPermissionBody(resp, policy)
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		needed := resp.Header.Get(policy.MissingFieldHeader)
		if needed != "" && fields[needed] == "" && policy.MayOmit(needed) {
			out.Verification, out.NeededField = cv1.ConnectorNeedsField, needed
		} else {
			out.Verification = cv1.ConnectorReviewRequired
		}
	case http.StatusUnauthorized:
		out.Verification = cv1.ConnectorRejected
	case http.StatusForbidden:
		out.Verification = cv1.ConnectorInsufficientRights
	default:
		out.Verification = cv1.ConnectorUnavailable
	}
	return out, nil
}

func verifiedPermissionBody(resp *http.Response, policy *ev1.ConnectorVerification) (cv1.ConnectorOutcome, string, string) {
	raw, err := readConnectorBody(resp.Body)
	if err != nil {
		return cv1.ConnectorUncertain, "", ""
	}
	defer clear(raw)
	var proof map[string]json.RawMessage
	var account string
	if json.Unmarshal(raw, &proof) != nil ||
		json.Unmarshal(proof[policy.AccountKey], &account) != nil || account == "" ||
		!matchesReviewedPermission(proof[policy.PermissionKey], policy.Permission) {
		return cv1.ConnectorInsufficientRights, "", ""
	}
	if proof := cv1.ProviderAccount(account); proof != "" {
		return cv1.ConnectorConfirmed, proof, account
	}
	return cv1.ConnectorInsufficientRights, "", ""
}

func matchesReviewedPermission(value json.RawMessage, approved string) bool {
	switch string(value) {
	case "true", "false":
		return string(value) == approved
	default:
		var text string
		return json.Unmarshal(value, &text) == nil && text == approved
	}
}

func providerAccountLabel(account string, secrets []string) string {
	if !cv1.ValidProviderLabel(account) {
		return ""
	}
	for _, value := range secrets {
		if value != "" && strings.Contains(account, value) {
			return ""
		}
	}
	return account
}
