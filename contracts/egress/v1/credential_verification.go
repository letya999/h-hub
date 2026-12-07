package v1

import (
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// CredentialOperationFailure maps an Egress boundary error without exposing peer data.
func CredentialOperationFailure(err error) cv1.ConnectorOutcome {
	switch herrors.CodeOf(err) {
	case herrors.CodeForbidden:
		return cv1.ConnectorRejected
	case herrors.CodeUnavailable:
		return cv1.ConnectorUnavailable
	case herrors.CodeInvalid:
		return cv1.ConnectorReviewRequired
	default:
		return cv1.ConnectorUncertain
	}
}

// CredentialVerification checks the Egress response before it crosses into Broker.
func CredentialVerification(outcome cv1.ConnectorOutcome, err error) cv1.ConnectorOutcome {
	if err != nil {
		return CredentialOperationFailure(err)
	}
	if !outcome.IsVerification() {
		return cv1.ConnectorReviewRequired
	}
	return outcome
}
